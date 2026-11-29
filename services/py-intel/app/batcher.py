"""Async dynamic micro-batcher with split text/vision batch caps for 2C4G OOM safety."""

from __future__ import annotations

import asyncio
import contextlib
import logging
from collections import deque
from dataclasses import dataclass
from typing import Any

from app.config import Settings
from app.model_manager import ModelManager, WorkerCrashedError

logger = logging.getLogger("py_intel.batcher")


@dataclass
class _PendingItem:
    payload: dict[str, Any]
    has_image: bool
    future: asyncio.Future[dict[str, Any]]


class DynamicBatcher:
    """Coalesces concurrent AnalyzeBatch items over a short wait window (default 15ms).

    Enforces dual caps per dispatched wave to prevent ONNX Runtime OOM on 2C4G hosts:
    - Total items per wave <= TEXT_MAX_BATCH (default 16)
    - Visual items (non-empty image_bytes) per wave <= VISION_MAX_BATCH (default 4)
    """

    def __init__(self, settings: Settings, manager: ModelManager) -> None:
        self._settings = settings
        self._manager = manager
        self._queue: deque[_PendingItem] = deque()
        self._wake_event = asyncio.Event()
        self._loop_task: asyncio.Task[None] | None = None
        self._closed = False

    def start(self) -> None:
        if self._loop_task is None or self._loop_task.done():
            self._closed = False
            self._loop_task = asyncio.create_task(self._run_loop(), name="dynamic-micro-batcher")

    async def stop(self) -> None:
        self._closed = True
        self._wake_event.set()
        if self._loop_task is not None:
            with contextlib.suppress(asyncio.CancelledError):
                await self._loop_task
            self._loop_task = None

    def _update_pending_gauge(self) -> None:
        self._manager.telemetry.set_pending_batch_size(len(self._queue))

    def _queue_ready_to_flush(self) -> bool:
        if len(self._queue) >= self._settings.text_max_batch:
            return True
        visual_count = sum(1 for entry in self._queue if entry.has_image)
        return visual_count >= self._settings.vision_max_batch

    async def submit_batch(self, items: list[dict[str, Any]]) -> list[dict[str, Any]]:
        """Enqueue all items from a caller RPC and resolve them in original caller order."""
        if not items:
            return []
        if self._closed:
            raise RuntimeError("dynamic batcher is stopped")
        if self._loop_task is None or self._loop_task.done():
            self.start()

        loop = asyncio.get_running_loop()
        futures: list[asyncio.Future[dict[str, Any]]] = []
        for item in items:
            fut: asyncio.Future[dict[str, Any]] = loop.create_future()
            self._queue.append(
                _PendingItem(
                    payload=item,
                    has_image=bool(item.get("image_bytes")),
                    future=fut,
                )
            )
            futures.append(fut)

        self._update_pending_gauge()
        self._wake_event.set()
        return list(await asyncio.gather(*futures))

    def _pop_next_wave(self) -> list[_PendingItem]:
        """Pop one wave obeying both TEXT_MAX_BATCH (16) and VISION_MAX_BATCH (4)."""
        wave: list[_PendingItem] = []
        visual_in_wave = 0

        while self._queue and len(wave) < self._settings.text_max_batch:
            head = self._queue[0]
            if head.has_image and visual_in_wave >= self._settings.vision_max_batch:
                # Preserve FIFO ordering for visual items without exceeding VISION_MAX_BATCH.
                break
            entry = self._queue.popleft()
            wave.append(entry)
            if entry.has_image:
                visual_in_wave += 1

        self._update_pending_gauge()
        return wave

    async def _run_loop(self) -> None:
        max_wait_s = self._settings.batch_max_wait_ms / 1000.0
        while not self._closed or self._queue:
            if not self._queue:
                self._wake_event.clear()
                if self._closed:
                    break
                await self._wake_event.wait()
                continue

            # Wait up to max_wait_ms to coalesce concurrent requests unless batch cap already hit.
            if not self._queue_ready_to_flush() and not self._closed:
                deadline = asyncio.get_running_loop().time() + max_wait_s
                while not self._queue_ready_to_flush() and not self._closed:
                    remaining = deadline - asyncio.get_running_loop().time()
                    if remaining <= 0:
                        break
                    self._wake_event.clear()
                    try:
                        await asyncio.wait_for(self._wake_event.wait(), timeout=remaining)
                    except TimeoutError:
                        break

            wave = self._pop_next_wave()
            if not wave:
                continue

            payloads = [entry.payload for entry in wave]
            try:
                results = await self._manager.analyze_batch(payloads)
                if len(results) != len(wave):
                    raise WorkerCrashedError(
                        f"worker returned {len(results)} results for {len(wave)} items"
                    )
                for entry, result in zip(wave, results, strict=True):
                    if not entry.future.done():
                        entry.future.set_result(result)
            except Exception as exc:
                logger.error("batch wave failed (%d items): %s", len(wave), exc)
                for entry in wave:
                    if not entry.future.done():
                        entry.future.set_result(
                            {
                                "item_id": entry.payload["item_id"],
                                "ocr_text": "",
                                "text_vec": [],
                                "image_vec": [],
                                "model_version": self._settings.model_version,
                                "inference_ms": 0,
                                "error_message": f"worker inference failed: {exc}",
                            }
                        )
