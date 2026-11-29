"""Subprocess-isolated model manager with spawn safety, self-healing, and idle RSS reclaim."""

from __future__ import annotations

import asyncio
import contextlib
import ctypes
import logging
import multiprocessing as mp
import threading
import time
from typing import Any

from app.config import Settings
from app.telemetry import TelemetrySnapshot, TelemetryTracker
from app.worker_proc import run_worker_loop

logger = logging.getLogger("py_intel.model_manager")


class WorkerCrashedError(RuntimeError):
    """Raised when the isolated inference subprocess dies or times out during an RPC."""


class ModelManager:
    """Supervises a single 'spawn' inference subprocess for ONNX & OCR execution.

    Key guarantees:
    - Always uses multiprocessing.get_context('spawn') (never fork, avoiding gRPC/ONNX deadlocks).
    - Lazy startup: does not spawn or download models until the first inference RPC arrives.
    - Self-healing: if the child exits unexpectedly or crashes, the broken handle is cleaned up
      and the next request transparently respawns a fresh worker without crashing gRPC.
    - Idle unload: terminates the worker after `idle_unload_seconds` so Linux reclaims 100% RSS.
    """

    def __init__(
        self,
        settings: Settings,
        telemetry: TelemetryTracker | None = None,
        worker_target: Any = run_worker_loop,
    ) -> None:
        self._settings = settings
        self._telemetry = telemetry or TelemetryTracker(settings.model_version)
        self._worker_target = worker_target

        # Explicitly enforce 'spawn' context (NEVER fork).
        self._mp_ctx = mp.get_context("spawn")
        self._models_loaded_flag = self._mp_ctx.Value(ctypes.c_bool, False)
        self._models_downloading_flag = self._mp_ctx.Value(ctypes.c_bool, False)

        self._lock = threading.Lock()
        self._proc: Any | None = None
        self._conn: Any | None = None
        self._in_flight = 0
        self._closed = False
        self._reaper_task: asyncio.Task[None] | None = None

    @property
    def telemetry(self) -> TelemetryTracker:
        return self._telemetry

    @property
    def worker_pid(self) -> int | None:
        proc = self._proc
        if proc is not None and proc.is_alive():
            return int(proc.pid)
        return None

    @property
    def is_worker_alive(self) -> bool:
        proc = self._proc
        return proc is not None and proc.is_alive()

    def start_reaper(self) -> None:
        """Start the background idle-unload reaper task on the running asyncio loop."""
        if self._reaper_task is None or self._reaper_task.done():
            self._reaper_task = asyncio.create_task(self._reaper_loop(), name="idle-unload-reaper")

    async def close(self) -> None:
        """Stop the idle reaper and terminate any active worker subprocess."""
        self._closed = True
        if self._reaper_task is not None:
            self._reaper_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await self._reaper_task
            self._reaper_task = None
        await asyncio.to_thread(self.unload_now)

    def unload_now(self) -> bool:
        """Synchronously terminate the worker subprocess so OS reclaims 100% of model RSS."""
        with self._lock:
            if self._proc is None:
                return False
            self._terminate_worker_locked(graceful=True)
            return True

    def get_telemetry_snapshot(self) -> TelemetrySnapshot:
        worker_pid = self.worker_pid
        return self._telemetry.snapshot(
            worker_pid=worker_pid,
            models_loaded=bool(self._models_loaded_flag.value) and worker_pid is not None,
            models_downloading=bool(self._models_downloading_flag.value) and worker_pid is not None,
        )

    def _spawn_worker_locked(self) -> None:
        if self._closed:
            raise WorkerCrashedError("model manager is closed")

        parent_conn, child_conn = self._mp_ctx.Pipe(duplex=True)
        proc = self._mp_ctx.Process(
            target=self._worker_target,
            args=(
                child_conn,
                self._settings,
                self._models_loaded_flag,
                self._models_downloading_flag,
            ),
            name="py-intel-onnx-worker",
            daemon=True,
        )
        proc.start()
        child_conn.close()

        # Wait for worker ready handshake
        if not parent_conn.poll(30.0):
            parent_conn.close()
            proc.terminate()
            proc.join(timeout=5.0)
            if proc.is_alive():
                proc.kill()
                proc.join(timeout=2.0)
            raise WorkerCrashedError("inference worker failed startup handshake within 30s")

        try:
            msg = parent_conn.recv()
        except Exception as exc:
            parent_conn.close()
            proc.terminate()
            proc.join(timeout=5.0)
            raise WorkerCrashedError(f"inference worker died during startup: {exc}") from exc

        if not isinstance(msg, dict) or not msg.get("ready"):
            parent_conn.close()
            proc.terminate()
            proc.join(timeout=5.0)
            raise WorkerCrashedError(f"unexpected worker startup payload: {msg!r}")

        self._proc = proc
        self._conn = parent_conn
        logger.info("spawned isolated inference worker pid=%s", proc.pid)

    def _terminate_worker_locked(self, *, graceful: bool) -> None:
        proc = self._proc
        conn = self._conn
        self._conn = None

        if conn is not None:
            if graceful and proc is not None and proc.is_alive():
                try:
                    conn.send({"op": "shutdown"})
                    if conn.poll(3.0):
                        conn.recv()
                except Exception:
                    pass
            with contextlib.suppress(Exception):
                conn.close()

        if proc is not None:
            if proc.is_alive():
                proc.join(timeout=3.0 if graceful else 0.2)
            if proc.is_alive():
                proc.terminate()
                proc.join(timeout=3.0)
            if proc.is_alive():
                proc.kill()
                proc.join(timeout=2.0)
            logger.info("unloaded inference worker pid=%s exitcode=%s", proc.pid, proc.exitcode)

        self._proc = None
        self._models_loaded_flag.value = False
        self._models_downloading_flag.value = False

    def _call_worker_sync(self, payload: dict[str, Any]) -> dict[str, Any]:
        with self._lock:
            self._in_flight += 1
            self._telemetry.touch_activity()
            try:
                if self._proc is None or not self._proc.is_alive() or self._conn is None:
                    if self._proc is not None:
                        logger.warning(
                            "detected dead worker pid=%s exitcode=%s; respawning",
                            self._proc.pid,
                            self._proc.exitcode,
                        )
                        self._terminate_worker_locked(graceful=False)
                    self._spawn_worker_locked()

                assert self._conn is not None
                assert self._proc is not None
                t0 = time.perf_counter()
                try:
                    self._conn.send(payload)
                    deadline = time.monotonic() + self._settings.worker_call_timeout_s
                    while True:
                        remaining = deadline - time.monotonic()
                        if remaining <= 0:
                            timeout_s = self._settings.worker_call_timeout_s
                            raise TimeoutError(f"worker RPC timed out after {timeout_s}s")
                        if self._conn.poll(min(0.25, remaining)):
                            resp = self._conn.recv()
                            break
                        if not self._proc.is_alive():
                            pid, code = self._proc.pid, self._proc.exitcode
                            raise EOFError(f"worker pid={pid} exited with code {code}")
                except (EOFError, BrokenPipeError, OSError, TimeoutError) as exc:
                    logger.error(
                        "inference worker crashed during op=%s: %s; cleaning up for auto-respawn",
                        payload.get("op"),
                        exc,
                    )
                    self._terminate_worker_locked(graceful=False)
                    raise WorkerCrashedError(str(exc)) from exc

                elapsed_ms = (time.perf_counter() - t0) * 1000.0
                self._telemetry.record_inference_ms(elapsed_ms)
                if not isinstance(resp, dict) or not resp.get("ok"):
                    err_msg = (
                        resp.get("error", "unknown worker error")
                        if isinstance(resp, dict)
                        else repr(resp)
                    )
                    raise RuntimeError(err_msg)
                return resp
            finally:
                self._in_flight -= 1
                self._telemetry.touch_activity()

    async def analyze_batch(self, items: list[dict[str, Any]]) -> list[dict[str, Any]]:
        if not items:
            return []
        resp = await asyncio.to_thread(
            self._call_worker_sync,
            {"op": "analyze_batch", "items": items},
        )
        return list(resp["results"])

    async def encode_query(self, query: str, include_image_space: bool) -> dict[str, Any]:
        return await asyncio.to_thread(
            self._call_worker_sync,
            {
                "op": "encode_query",
                "query": query,
                "include_image_space": include_image_space,
            },
        )

    async def recluster_items(
        self,
        points: list[dict[str, Any]],
        min_cluster_size: int,
    ) -> list[dict[str, Any]]:
        resp = await asyncio.to_thread(
            self._call_worker_sync,
            {
                "op": "recluster",
                "points": points,
                "min_cluster_size": min_cluster_size,
            },
        )
        return list(resp["clusters"])

    async def _reaper_loop(self) -> None:
        poll_s = self._settings.reaper_poll_interval_s
        half_idle = self._settings.idle_unload_seconds / 2.0
        interval = max(0.05, min(poll_s, half_idle))
        while not self._closed:
            await asyncio.sleep(interval)
            if not self.is_worker_alive:
                continue
            if self._telemetry.idle_seconds() < self._settings.idle_unload_seconds:
                continue
            await asyncio.to_thread(self._try_idle_unload_sync)

    def _try_idle_unload_sync(self) -> None:
        if not self._lock.acquire(blocking=False):
            return
        try:
            if (
                self._proc is not None
                and self._in_flight == 0
                and self._telemetry.idle_seconds() >= self._settings.idle_unload_seconds
            ):
                logger.info(
                    "idle_unload_seconds=%ss reached; unloading inference worker to reclaim RSS",
                    self._settings.idle_unload_seconds,
                )
                self._terminate_worker_locked(graceful=True)
        finally:
            self._lock.release()
