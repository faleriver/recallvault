"""End-to-end ONNX Runtime gRPC integration & 8-concurrent-high-res-image RSS stress test.

Runs automatically when cached models exist in repo `.cache/models` or `RUN_ONNX_TESTS=1`.
"""

from __future__ import annotations

import asyncio
import io
import os
from pathlib import Path

import grpc
import numpy as np
import psutil
import pytest
from PIL import Image, ImageDraw

from app.config import Settings
from app.gen.intel.v1 import intel_pb2, intel_pb2_grpc
from app.grpc_server import create_grpc_server

REPO_CACHE_DIR = Path(__file__).resolve().parents[3] / ".cache" / "models"
HAS_LOCAL_MODELS = REPO_CACHE_DIR.exists() and any(REPO_CACHE_DIR.iterdir())
RUN_ONNX_TESTS = os.environ.get("RUN_ONNX_TESTS", "") == "1" or HAS_LOCAL_MODELS


def _make_hires_screenshot(idx: int, width: int = 2560, height: int = 1440) -> bytes:
    """Create a realistic high-resolution screenshot (>1600px) with crisp error text."""
    bg = (22 + (idx * 7) % 40, 26 + (idx * 11) % 40, 34 + (idx * 13) % 40)
    img = Image.new("RGB", (width, height), color=bg)
    draw = ImageDraw.Draw(img)
    draw.rectangle([60, 60, width - 60, height - 60], outline=(230, 70, 70), width=10)
    draw.text((140, 180), f"ERROR #{idx}: ECONNREFUSED 127.0.0.1:5432", fill=(255, 120, 120))
    draw.text((140, 260), "PostgreSQL pgvector HNSW timeout on batch", fill=(240, 240, 240))
    buf = io.BytesIO()
    img.save(buf, format="JPEG", quality=85)
    return buf.getvalue()


@pytest.mark.skipif(not RUN_ONNX_TESTS, reason="ONNX model cache not present; set RUN_ONNX_TESTS=1")
@pytest.mark.asyncio
async def test_concurrent_8_hires_images_peak_rss_under_1450mb_and_idle_reclaim() -> None:
    """Verifies real gRPC + ONNX stack under 8 concurrent 2560x1440 images stays < 1450 MB RSS."""
    cache_dir = Path(os.environ.get("MODEL_CACHE_DIR", str(REPO_CACHE_DIR)))
    cfg = Settings(
        grpc_addr="127.0.0.1:0",
        model_cache_dir=cache_dir,
        idle_unload_seconds=2,
        reaper_poll_interval_s=0.2,
        onnx_intra_threads=2,
        text_max_batch=16,
        vision_max_batch=4,
        batch_max_wait_ms=15,
        max_ocr_image_dim=1600,
    )

    server, mgr, batcher, port = await create_grpc_server(cfg)
    await server.start()

    parent_baseline_mb = psutil.Process(os.getpid()).memory_info().rss / (1024 * 1024)
    peak_rss_bytes = 0
    sampling_done = asyncio.Event()

    try:
        async with grpc.aio.insecure_channel(
            f"127.0.0.1:{port}",
            options=[
                ("grpc.max_receive_message_length", cfg.max_grpc_msg_bytes),
                ("grpc.max_send_message_length", cfg.max_grpc_msg_bytes),
            ],
        ) as ch:
            stub = intel_pb2_grpc.IntelligenceServiceStub(ch)

            async def _poll_rss() -> None:
                nonlocal peak_rss_bytes
                while not sampling_done.is_set():
                    snap = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
                    peak_rss_bytes = max(peak_rss_bytes, int(snap.rss_memory_bytes))
                    await asyncio.sleep(0.1)

            poller = asyncio.create_task(_poll_rss())
            try:
                # Fire 8 concurrent high-res (2560x1440) screenshot ingestion RPCs simultaneously
                hires_imgs = [_make_hires_screenshot(i) for i in range(8)]
                rpc_tasks = [
                    stub.AnalyzeBatch(
                        intel_pb2.AnalyzeBatchRequest(
                            items=[
                                intel_pb2.AnalyzeItemInput(
                                    item_id=f"hires-{i}",
                                    kind="screenshot",
                                    image_bytes=hires_imgs[i],
                                    text_content=f"High-res screenshot {i} database error",
                                    run_ocr=True,
                                )
                            ]
                        )
                    )
                    for i in range(8)
                ]
                responses = await asyncio.gather(*rpc_tasks)

                # Also exercise EncodeQuery (both 384d E5 and 768d SigLIP 2 text tower)
                q_resp = await stub.EncodeQuery(
                    intel_pb2.EncodeQueryRequest(
                        query="dark error screenshot with red border",
                        include_image_space=True,
                    )
                )
                assert len(q_resp.text_vec) == 384
                assert len(q_resp.image_vec) == 768

                # Final RSS sample with all 3 models hot
                snap_hot = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
                peak_rss_bytes = max(peak_rss_bytes, int(snap_hot.rss_memory_bytes))
                assert snap_hot.models_loaded is True
            finally:
                sampling_done.set()
                await poller

            # Validate all 8 results
            q_img_vec = np.asarray(q_resp.image_vec, dtype=np.float32)
            for i, resp in enumerate(responses):
                assert len(resp.results) == 1
                item_res = resp.results[0]
                assert item_res.item_id == f"hires-{i}"
                assert item_res.error_message == ""
                assert len(item_res.text_vec) == 384
                assert len(item_res.image_vec) == 768
                assert "ECONNREFUSED" in item_res.ocr_text or "5432" in item_res.ocr_text
                # Sanity check cosine alignment against SigLIP 2 query
                sim = float(np.dot(q_img_vec, np.asarray(item_res.image_vec, dtype=np.float32)))
                assert sim > 0.05

            peak_rss_mb = peak_rss_bytes / (1024 * 1024)
            print(
                f"\n[STRESS] 8x 2560x1440 peak RSS (parent+worker): {peak_rss_mb:.1f} MB "
                f"(pytest parent baseline: {parent_baseline_mb:.1f} MB)"
            )
            assert peak_rss_mb < 1450.0, (
                f"Peak RSS {peak_rss_mb:.1f} MB exceeded 1450 MB safety cap!"
            )

            # Wait for idle unload reaper (2s) and confirm physical RSS reclaimed
            await asyncio.sleep(2.8)
            snap_idle = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
            idle_rss_mb = snap_idle.rss_memory_bytes / (1024 * 1024)
            parent_now_mb = psutil.Process(os.getpid()).memory_info().rss / (1024 * 1024)
            print(
                f"[STRESS] Post-unload idle RSS: {idle_rss_mb:.1f} MB "
                f"(reclaimed: {peak_rss_mb - idle_rss_mb:.1f} MB)"
            )
            assert mgr.worker_pid is None
            assert snap_idle.models_loaded is False
            assert idle_rss_mb < peak_rss_mb - 600.0
            # Allow <=25 MB above parent-only RSS for Python's spawn resource_tracker daemon.
            assert abs(idle_rss_mb - parent_now_mb) < 25.0
    finally:
        await server.stop(grace=2.0)
        await batcher.stop()
        await mgr.close()
