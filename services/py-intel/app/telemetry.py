"""Runtime RSS memory and inference latency telemetry for adaptive Go backpressure."""

from __future__ import annotations

import contextlib
import os
import threading
import time
from collections import deque
from dataclasses import dataclass

import psutil


def get_process_tree_rss_bytes(worker_pid: int | None = None) -> int:
    """Return combined RSS bytes of the parent gRPC process and isolated worker subprocess.

    Counting both parent and worker subprocess is mandatory so Go's adaptive
    backpressure sees real ONNX memory pressure rather than only the ~50 MB parent.
    """
    seen_pids: set[int] = set()
    total_rss = 0

    def _add_pid(pid: int) -> None:
        nonlocal total_rss
        if pid in seen_pids:
            return
        seen_pids.add(pid)
        try:
            proc = psutil.Process(pid)
            total_rss += int(proc.memory_info().rss)
            for child in proc.children(recursive=True):
                if child.pid not in seen_pids:
                    seen_pids.add(child.pid)
                    with contextlib.suppress(psutil.NoSuchProcess, psutil.AccessDenied):
                        total_rss += int(child.memory_info().rss)
        except (psutil.NoSuchProcess, psutil.AccessDenied):
            pass

    _add_pid(os.getpid())
    if worker_pid is not None:
        _add_pid(worker_pid)
    return total_rss


@dataclass(frozen=True)
class TelemetrySnapshot:
    rss_memory_bytes: int
    models_loaded: bool
    models_downloading: bool
    pending_batch_size: int
    avg_inference_ms: float
    model_version: str
    idle_seconds: int


class TelemetryTracker:
    """Thread-safe metrics tracker queried by GetWorkerTelemetry."""

    def __init__(self, model_version: str, window_size: int = 100) -> None:
        self._lock = threading.Lock()
        self._model_version = model_version
        self._latencies_ms: deque[float] = deque(maxlen=window_size)
        self._pending_batch_size = 0
        self._last_activity = time.monotonic()

    def touch_activity(self) -> None:
        with self._lock:
            self._last_activity = time.monotonic()

    def idle_seconds(self) -> int:
        with self._lock:
            return max(0, int(time.monotonic() - self._last_activity))

    def set_pending_batch_size(self, count: int) -> None:
        with self._lock:
            self._pending_batch_size = max(0, count)

    def record_inference_ms(self, duration_ms: float) -> None:
        with self._lock:
            self._latencies_ms.append(max(0.0, duration_ms))
            self._last_activity = time.monotonic()

    def snapshot(
        self,
        *,
        worker_pid: int | None,
        models_loaded: bool,
        models_downloading: bool,
    ) -> TelemetrySnapshot:
        with self._lock:
            avg_ms = (
                sum(self._latencies_ms) / len(self._latencies_ms) if self._latencies_ms else 0.0
            )
            pending = self._pending_batch_size
            idle_s = max(0, int(time.monotonic() - self._last_activity))
            version = self._model_version

        return TelemetrySnapshot(
            rss_memory_bytes=get_process_tree_rss_bytes(worker_pid),
            models_loaded=models_loaded,
            models_downloading=models_downloading,
            pending_batch_size=pending,
            avg_inference_ms=round(avg_ms, 2),
            model_version=version,
            idle_seconds=idle_s,
        )
