"""Async gRPC server for RecallVault IntelligenceService."""

from __future__ import annotations

import asyncio
import logging
import signal

import grpc

from app.batcher import DynamicBatcher
from app.config import Settings
from app.gen.intel.v1 import intel_pb2, intel_pb2_grpc
from app.model_manager import ModelManager, WorkerCrashedError
from app.otel_tracing import grpc_span, init_tracing, shutdown_tracing

logger = logging.getLogger("py_intel.grpc")


class IntelligenceServicer(intel_pb2_grpc.IntelligenceServiceServicer):
    """gRPC handler bridging IntelligenceService RPCs to DynamicBatcher and ModelManager."""

    def __init__(self, settings: Settings, manager: ModelManager, batcher: DynamicBatcher) -> None:
        self._settings = settings
        self._manager = manager
        self._batcher = batcher

    async def AnalyzeBatch(  # noqa: N802
        self,
        request: intel_pb2.AnalyzeBatchRequest,
        context: grpc.aio.ServicerContext,
    ) -> intel_pb2.AnalyzeBatchResponse:
        with grpc_span(
            "py_intel.AnalyzeBatch",
            context,
            {"rpc.system": "grpc", "recall.batch.size": len(request.items)},
        ):
            items = [
                {
                    "item_id": item.item_id,
                    "kind": item.kind,
                    "image_bytes": bytes(item.image_bytes),
                    "text_content": item.text_content,
                    "run_ocr": bool(item.run_ocr),
                }
                for item in request.items
            ]
            results = await self._batcher.submit_batch(items)
            return intel_pb2.AnalyzeBatchResponse(
                results=[
                    intel_pb2.AnalyzeItemResult(
                        item_id=r["item_id"],
                        ocr_text=r["ocr_text"],
                        text_vec=r["text_vec"],
                        image_vec=r["image_vec"],
                        model_version=r["model_version"],
                        inference_ms=r["inference_ms"],
                        error_message=r["error_message"],
                    )
                    for r in results
                ]
            )

    async def EncodeQuery(  # noqa: N802
        self,
        request: intel_pb2.EncodeQueryRequest,
        context: grpc.aio.ServicerContext,
    ) -> intel_pb2.EncodeQueryResponse:
        with grpc_span(
            "py_intel.EncodeQuery",
            context,
            {
                "rpc.system": "grpc",
                "recall.include_image_space": bool(request.include_image_space),
            },
        ):
            try:
                res = await self._manager.encode_query(
                    request.query,
                    include_image_space=bool(request.include_image_space),
                )
            except WorkerCrashedError as exc:
                await context.abort(grpc.StatusCode.UNAVAILABLE, f"inference worker crashed: {exc}")
            except Exception as exc:
                await context.abort(grpc.StatusCode.INTERNAL, f"encode_query failed: {exc}")

            return intel_pb2.EncodeQueryResponse(
                text_vec=res["text_vec"],
                image_vec=res["image_vec"],
                inference_ms=res["inference_ms"],
                model_version=res["model_version"],
            )

    async def ReclusterItems(  # noqa: N802
        self,
        request: intel_pb2.ReclusterItemsRequest,
        context: grpc.aio.ServicerContext,
    ) -> intel_pb2.ReclusterItemsResponse:
        with grpc_span(
            "py_intel.ReclusterItems",
            context,
            {"rpc.system": "grpc", "recall.points": len(request.points)},
        ):
            points = [
                {
                    "item_id": p.item_id,
                    "vec": list(p.vec),
                    "title_hint": p.title_hint,
                }
                for p in request.points
            ]
            try:
                clusters = await self._manager.recluster_items(
                    points,
                    min_cluster_size=int(request.min_cluster_size or 3),
                )
            except WorkerCrashedError as exc:
                await context.abort(grpc.StatusCode.UNAVAILABLE, f"inference worker crashed: {exc}")
            except Exception as exc:
                await context.abort(grpc.StatusCode.INTERNAL, f"recluster failed: {exc}")

            return intel_pb2.ReclusterItemsResponse(
                clusters=[
                    intel_pb2.ClusterAssignment(
                        cluster_index=c["cluster_index"],
                        suggested_label=c["suggested_label"],
                        item_ids=c["item_ids"],
                        centroid_vec=c["centroid_vec"],
                    )
                    for c in clusters
                ]
            )

    async def GetWorkerTelemetry(  # noqa: N802
        self,
        request: intel_pb2.GetWorkerTelemetryRequest,
        context: grpc.aio.ServicerContext,
    ) -> intel_pb2.GetWorkerTelemetryResponse:
        snap = self._manager.get_telemetry_snapshot()
        return intel_pb2.GetWorkerTelemetryResponse(
            rss_memory_bytes=snap.rss_memory_bytes,
            models_loaded=snap.models_loaded,
            models_downloading=snap.models_downloading,
            pending_batch_size=snap.pending_batch_size,
            avg_inference_ms=snap.avg_inference_ms,
            model_version=snap.model_version,
            idle_seconds=snap.idle_seconds,
        )


async def create_grpc_server(
    settings: Settings,
    manager: ModelManager | None = None,
) -> tuple[grpc.aio.Server, ModelManager, DynamicBatcher, int]:
    """Create and bind an async gRPC server (does not block on model loading)."""
    mgr = manager or ModelManager(settings)
    batcher = DynamicBatcher(settings, mgr)
    batcher.start()
    mgr.start_reaper()

    options = [
        ("grpc.max_receive_message_length", settings.max_grpc_msg_bytes),
        ("grpc.max_send_message_length", settings.max_grpc_msg_bytes),
    ]
    server = grpc.aio.server(options=options)
    servicer = IntelligenceServicer(settings, mgr, batcher)
    intel_pb2_grpc.add_IntelligenceServiceServicer_to_server(servicer, server)
    bound_port = server.add_insecure_port(settings.grpc_addr)
    if bound_port == 0:
        await batcher.stop()
        await mgr.close()
        raise RuntimeError(f"failed to bind gRPC server on {settings.grpc_addr}")
    return server, mgr, batcher, bound_port


async def serve(settings: Settings | None = None) -> None:
    """Run the py-intel gRPC server until SIGINT/SIGTERM."""
    cfg = settings or Settings.from_env()
    init_tracing()
    server, mgr, batcher, bound_port = await create_grpc_server(cfg)
    await server.start()
    logger.info(
        "py-intel gRPC listening on %s (port=%d, text_batch=%d, vision_batch=%d, idle_unload=%ds)",
        cfg.grpc_addr,
        bound_port,
        cfg.text_max_batch,
        cfg.vision_max_batch,
        cfg.idle_unload_seconds,
    )

    stop_event = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        loop.add_signal_handler(sig, stop_event.set)

    await stop_event.wait()
    logger.info("shutting down py-intel gRPC server...")
    await server.stop(grace=5.0)
    await batcher.stop()
    await mgr.close()
    shutdown_tracing()
    logger.info("py-intel shutdown complete")


def main() -> None:
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s %(levelname)s [%(name)s] %(message)s",
    )
    asyncio.run(serve())


if __name__ == "__main__":
    main()
