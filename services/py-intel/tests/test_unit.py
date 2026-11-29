"""Unit tests for py-intel pipelines, dual-cap batcher, spawn isolation & self-healing."""

from __future__ import annotations

import asyncio
import io
import os
import signal
import time
from typing import Any

import grpc
import numpy as np
import psutil
import pytest
from PIL import Image

from app.batcher import DynamicBatcher
from app.config import Settings
from app.gen.intel.v1 import intel_pb2, intel_pb2_grpc
from app.grpc_server import create_grpc_server
from app.model_manager import ModelManager, WorkerCrashedError
from app.pipelines.cluster import ClusterInputPoint, recluster_vectors
from app.pipelines.embed import SigLIP2Embedder
from app.pipelines.ocr import decode_and_downscale_image


def _make_jpeg_bytes(width: int, height: int, color: tuple[int, int, int] = (40, 80, 120)) -> bytes:
    img = Image.new("RGB", (width, height), color=color)
    buf = io.BytesIO()
    img.save(buf, format="JPEG", quality=80)
    return buf.getvalue()


def _mock_spawn_worker(
    conn: Any,
    settings: Settings,
    models_loaded_flag: Any,
    models_downloading_flag: Any,
) -> None:
    """Lightweight spawned subprocess used to test IPC, RSS accounting, crash recovery & unload."""
    # Allocate ~16 MB buffer so child RSS is distinctly observable above parent RSS.
    balloon = bytearray(16 * 1024 * 1024)
    balloon[0] = 1
    models_loaded_flag.value = True
    models_downloading_flag.value = False
    conn.send({"ready": True})

    while True:
        try:
            req = conn.recv()
        except EOFError:
            break
        op = req.get("op")
        if op == "shutdown":
            conn.send({"ok": True})
            break
        if op == "analyze_batch":
            items = req["items"]
            if any(it.get("text_content") == "__CRASH_WORKER__" for it in items):
                os._exit(137)
            results = [
                {
                    "item_id": it["item_id"],
                    "ocr_text": f"ocr:{it['item_id']}",
                    "text_vec": [0.1] * 384,
                    "image_vec": [0.2] * 768 if it.get("image_bytes") else [],
                    "model_version": settings.model_version,
                    "inference_ms": 5,
                    "error_message": "",
                }
                for it in items
            ]
            conn.send({"ok": True, "results": results, "batch_ms": 5})
        elif op == "encode_query":
            if req.get("query") == "__CRASH_WORKER__":
                os._exit(137)
            conn.send(
                {
                    "ok": True,
                    "text_vec": [0.1] * 384,
                    "image_vec": [0.2] * 768 if req.get("include_image_space") else [],
                    "inference_ms": 3,
                    "model_version": settings.model_version,
                }
            )
        elif op == "recluster":
            conn.send({"ok": True, "clusters": [], "elapsed_ms": 1})
        else:
            conn.send({"ok": False, "error": f"unknown op {op}"})


def test_decode_and_downscale_caps_longest_edge_at_1600() -> None:
    big = _make_jpeg_bytes(3200, 1800)
    resized = decode_and_downscale_image(big, max_dim=1600)
    assert resized.size == (1600, 900)

    portrait = _make_jpeg_bytes(1200, 2400)
    resized_portrait = decode_and_downscale_image(portrait, max_dim=1600)
    assert resized_portrait.size == (800, 1600)

    small = _make_jpeg_bytes(800, 600)
    untouched = decode_and_downscale_image(small, max_dim=1600)
    assert untouched.size == (800, 600)


def test_siglip2_forbids_int8_vision_model() -> None:
    bad_settings = Settings(siglip2_vision_file="onnx/vision_model_int8.onnx")
    with pytest.raises(ValueError, match="ConvInteger"):
        SigLIP2Embedder(bad_settings)


def test_hdbscan_recluster_produces_centroids_and_labels() -> None:
    rng = np.random.default_rng(42)
    base_a = np.zeros(384, dtype=np.float32)
    base_a[0] = 1.0
    base_b = np.zeros(384, dtype=np.float32)
    base_b[1] = 1.0

    points: list[ClusterInputPoint] = []
    for i in range(5):
        v = base_a + rng.normal(0, 0.01, size=384).astype(np.float32)
        points.append(
            ClusterInputPoint(item_id=f"pg-{i}", vec=v, title_hint=f"PostgreSQL pgvector HNSW {i}")
        )
    for i in range(5):
        v = base_b + rng.normal(0, 0.01, size=384).astype(np.float32)
        points.append(
            ClusterInputPoint(item_id=f"go-{i}", vec=v, title_hint=f"Golang 并发协程优化 {i}")
        )

    clusters = recluster_vectors(points, min_cluster_size=3)
    assert len(clusters) == 2
    for c in clusters:
        assert len(c.item_ids) == 5
        assert len(c.centroid_vec) == 384
        assert abs(float(np.linalg.norm(c.centroid_vec)) - 1.0) < 1e-4
        assert c.suggested_label != ""

    # Small input below min_cluster_size returns empty list cleanly
    assert recluster_vectors(points[:2], min_cluster_size=3) == []


@pytest.mark.asyncio
async def test_dynamic_batcher_enforces_split_text_and_vision_caps() -> None:
    observed_waves: list[tuple[int, int]] = []

    class FakeManager:
        def __init__(self) -> None:
            from app.telemetry import TelemetryTracker

            self.telemetry = TelemetryTracker("fake")

        async def analyze_batch(self, items: list[dict[str, Any]]) -> list[dict[str, Any]]:
            img_count = sum(1 for x in items if x.get("image_bytes"))
            observed_waves.append((len(items), img_count))
            await asyncio.sleep(0.005)
            return [
                {
                    "item_id": x["item_id"],
                    "ocr_text": "",
                    "text_vec": [0.0] * 384,
                    "image_vec": [0.0] * 768 if x.get("image_bytes") else [],
                    "model_version": "fake",
                    "inference_ms": 1,
                    "error_message": "",
                }
                for x in items
            ]

    cfg = Settings(text_max_batch=16, vision_max_batch=4, batch_max_wait_ms=10)
    batcher = DynamicBatcher(cfg, FakeManager())  # type: ignore[arg-type]
    batcher.start()
    try:
        # 8 concurrent visual items MUST split into waves with <= 4 visual items each
        img_calls = [
            batcher.submit_batch(
                [
                    {
                        "item_id": f"img-{i}",
                        "kind": "screenshot",
                        "image_bytes": b"fakeimg",
                        "text_content": "",
                        "run_ocr": True,
                    }
                ]
            )
            for i in range(8)
        ]
        res_groups = await asyncio.gather(*img_calls)
        assert [g[0]["item_id"] for g in res_groups] == [f"img-{i}" for i in range(8)]
        assert len(observed_waves) >= 2
        assert all(vis <= 4 for _, vis in observed_waves)

        observed_waves.clear()
        # 16 text-only items can coalesce up to 16 in a single wave
        text_items = [
            {
                "item_id": f"txt-{i}",
                "kind": "note",
                "image_bytes": b"",
                "text_content": f"note {i}",
                "run_ocr": False,
            }
            for i in range(16)
        ]
        res_txt = await batcher.submit_batch(text_items)
        assert len(res_txt) == 16
        assert observed_waves == [(16, 0)]
    finally:
        await batcher.stop()


@pytest.mark.asyncio
async def test_spawn_worker_telemetry_crash_recovery_and_idle_unload() -> None:
    cfg = Settings(
        grpc_addr="127.0.0.1:0",
        idle_unload_seconds=1,
        reaper_poll_interval_s=0.1,
        batch_max_wait_ms=5,
    )
    mgr = ModelManager(cfg, worker_target=_mock_spawn_worker)
    server, mgr, batcher, port = await create_grpc_server(cfg, manager=mgr)
    await server.start()

    try:
        async with grpc.aio.insecure_channel(f"127.0.0.1:{port}") as ch:
            stub = intel_pb2_grpc.IntelligenceServiceStub(ch)

            # 1. Before first inference, worker is lazily NOT spawned
            t_cold = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
            assert t_cold.models_loaded is False
            assert mgr.worker_pid is None

            # 2. First EncodeQuery spawns worker; telemetry reports parent + child RSS
            q1 = await stub.EncodeQuery(
                intel_pb2.EncodeQueryRequest(query="hello", include_image_space=True)
            )
            assert len(q1.text_vec) == 384
            assert len(q1.image_vec) == 768
            first_pid = mgr.worker_pid
            assert first_pid is not None

            parent_only_rss = int(psutil.Process(os.getpid()).memory_info().rss)
            t_warm = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
            assert t_warm.models_loaded is True
            assert t_warm.rss_memory_bytes > parent_only_rss + 10 * 1024 * 1024

            # 3. Crash mid-flight via __CRASH_WORKER__ in AnalyzeBatch -> returns error, survives
            bad_resp = await stub.AnalyzeBatch(
                intel_pb2.AnalyzeBatchRequest(
                    items=[
                        intel_pb2.AnalyzeItemInput(
                            item_id="boom-1",
                            kind="note",
                            text_content="__CRASH_WORKER__",
                        )
                    ]
                )
            )
            assert len(bad_resp.results) == 1
            assert "failed" in bad_resp.results[0].error_message.lower()
            assert mgr.worker_pid is None

            # 4. Next RPC automatically respawns a fresh worker PID and succeeds!
            q2 = await stub.EncodeQuery(
                intel_pb2.EncodeQueryRequest(query="recovered", include_image_space=False)
            )
            assert len(q2.text_vec) == 384
            second_pid = mgr.worker_pid
            assert second_pid is not None
            assert second_pid != first_pid

            # 5. External SIGKILL also auto-recovers on next request
            os.kill(second_pid, signal.SIGKILL)
            deadline = time.monotonic() + 2.0
            while mgr.is_worker_alive and time.monotonic() < deadline:
                await asyncio.sleep(0.05)

            q3 = await stub.EncodeQuery(
                intel_pb2.EncodeQueryRequest(query="after sigkill", include_image_space=False)
            )
            assert len(q3.text_vec) == 384
            third_pid = mgr.worker_pid
            assert third_pid is not None
            assert third_pid != second_pid

            # 6. Idle unload reaper terminates worker automatically after 1s idle
            await asyncio.sleep(1.5)
            assert mgr.worker_pid is None
            t_unloaded = await stub.GetWorkerTelemetry(intel_pb2.GetWorkerTelemetryRequest())
            assert t_unloaded.models_loaded is False
    finally:
        await server.stop(grace=2.0)
        await batcher.stop()
        await mgr.close()


def test_worker_crashed_error_type() -> None:
    assert issubclass(WorkerCrashedError, RuntimeError)


def test_otel_noop_by_default_and_grpc_traceparent_propagation(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    from app import otel_tracing

    monkeypatch.delenv("OTEL_EXPORTER_OTLP_ENDPOINT", raising=False)
    assert otel_tracing.init_tracing() is False
    assert otel_tracing.is_enabled() is False

    # Enable with in-memory span exporter to verify W3C traceparent extraction from gRPC metadata
    from opentelemetry import propagate, trace
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import SimpleSpanProcessor
    from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(exporter))
    monkeypatch.setattr(otel_tracing, "_ENABLED", True)
    monkeypatch.setattr(otel_tracing, "_TRACER", provider.get_tracer("test"))
    monkeypatch.setattr(otel_tracing, "_PROPAGATE", propagate)
    monkeypatch.setattr(otel_tracing, "_SPAN_KIND_SERVER", trace.SpanKind.SERVER)

    trace_id_hex = "4bf92f3577b34da6a3ce929d0e0e4736"
    parent_span_hex = "00f067aa0ba902b7"

    class _FakeGrpcCtx:
        def invocation_metadata(self) -> list[tuple[str, str]]:
            return [("traceparent", f"00-{trace_id_hex}-{parent_span_hex}-01")]

    with otel_tracing.grpc_span("py_intel.AnalyzeBatch", _FakeGrpcCtx(), {"batch.size": 2}):
        pass

    spans = exporter.get_finished_spans()
    assert len(spans) == 1
    assert f"{spans[0].context.trace_id:032x}" == trace_id_hex
    assert spans[0].parent is not None
    assert f"{spans[0].parent.span_id:016x}" == parent_span_hex
    provider.shutdown()
