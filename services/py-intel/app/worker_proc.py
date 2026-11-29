"""Isolated inference worker subprocess entrypoint (spawned via multiprocessing 'spawn').

IMPORTANT: Heavy ML libraries (onnxruntime, rapidocr_onnxruntime, cv2, tokenizers,
scikit-learn) are imported ONLY inside this subprocess so the parent gRPC server stays
at ~50 MB RSS and OS immediately reclaims 100% of model memory on idle unload.
"""

from __future__ import annotations

import contextlib
import gc
import logging
import os
import time
from typing import Any

from app.config import Settings

logger = logging.getLogger("py_intel.worker")


def run_worker_loop(
    conn: Any,
    settings: Settings,
    models_loaded_flag: Any,
    models_downloading_flag: Any,
) -> None:
    """Main IPC loop running inside the isolated 'spawn' inference child process."""
    # Ensure glibc arena count stays bounded inside the inference worker.
    os.environ.setdefault("MALLOC_ARENA_MAX", "2")

    import numpy as np

    from app.pipelines.cluster import ClusterInputPoint, recluster_vectors
    from app.pipelines.embed import SigLIP2Embedder, TextEmbedder, trim_process_heap
    from app.pipelines.ocr import OCRPipeline, decode_and_downscale_image

    def _on_download_state(downloading: bool) -> None:
        models_downloading_flag.value = downloading

    ocr_pipe = OCRPipeline(
        max_image_dim=settings.max_ocr_image_dim,
        intra_threads=settings.onnx_intra_threads,
    )
    text_embedder = TextEmbedder(settings, on_download_state=_on_download_state)
    siglip2_embedder = SigLIP2Embedder(settings, on_download_state=_on_download_state)

    def _refresh_loaded_flag() -> None:
        models_loaded_flag.value = (
            ocr_pipe.is_loaded or text_embedder.is_loaded or siglip2_embedder.is_loaded
        )

    def _handle_analyze_batch(items: list[dict[str, Any]]) -> dict[str, Any]:
        t0 = time.perf_counter()
        n = len(items)
        errors: list[str] = [""] * n
        ocr_texts: list[str] = [""] * n
        decoded_images: dict[int, Any] = {}

        # Step 1: Decode + downscale (>1600px) + optional RapidOCR per item (error-isolated)
        for idx, item in enumerate(items):
            raw_img: bytes = item.get("image_bytes") or b""
            if not raw_img:
                continue
            try:
                img = decode_and_downscale_image(raw_img, max_dim=settings.max_ocr_image_dim)
                decoded_images[idx] = img
                if item.get("run_ocr", False):
                    ocr_texts[idx] = ocr_pipe.extract_text(img)
            except Exception as exc:
                errors[idx] = f"image/ocr failed: {exc}"

        # Step 2: 768-dim SigLIP 2 visual embeddings (chunked strictly at VISION_MAX_BATCH=4)
        image_vecs: dict[int, list[float]] = {}
        valid_img_indices = sorted(decoded_images.keys())
        if valid_img_indices:
            try:
                imgs_list = [decoded_images[i] for i in valid_img_indices]
                vis_mat = siglip2_embedder.encode_images(imgs_list)
                for pos, orig_idx in enumerate(valid_img_indices):
                    image_vecs[orig_idx] = vis_mat[pos].tolist()
            except Exception as exc:
                for orig_idx in valid_img_indices:
                    if not errors[orig_idx]:
                        errors[orig_idx] = f"siglip2 vision failed: {exc}"

        # Release decoded PIL images promptly before text embedding pass
        decoded_images.clear()

        # Step 3: 384-dim multilingual-e5-small passage embeddings (chunked at TEXT_MAX_BATCH=16)
        text_vecs: dict[int, list[float]] = {}
        text_indices: list[int] = []
        passages: list[str] = []
        for idx, item in enumerate(items):
            if errors[idx]:
                continue
            parts = [
                str(item.get("text_content") or "").strip(),
                ocr_texts[idx].strip(),
            ]
            combined = "\n".join(p for p in parts if p)
            if combined:
                text_indices.append(idx)
                passages.append(combined)

        if passages:
            try:
                txt_mat = text_embedder.encode_passages(passages)
                for pos, orig_idx in enumerate(text_indices):
                    text_vecs[orig_idx] = txt_mat[pos].tolist()
            except Exception as exc:
                for orig_idx in text_indices:
                    if not errors[orig_idx]:
                        errors[orig_idx] = f"e5 text embedding failed: {exc}"

        _refresh_loaded_flag()
        trim_process_heap()
        total_ms = max(1, int(round((time.perf_counter() - t0) * 1000)))
        per_item_ms = max(1, total_ms // max(1, n))

        results = []
        for idx, item in enumerate(items):
            results.append(
                {
                    "item_id": item["item_id"],
                    "ocr_text": ocr_texts[idx],
                    "text_vec": text_vecs.get(idx, []),
                    "image_vec": image_vecs.get(idx, []),
                    "model_version": settings.model_version,
                    "inference_ms": per_item_ms,
                    "error_message": errors[idx],
                }
            )
        return {"ok": True, "results": results, "batch_ms": total_ms}

    def _handle_encode_query(payload: dict[str, Any]) -> dict[str, Any]:
        t0 = time.perf_counter()
        query = str(payload.get("query") or "").strip()
        include_image_space = bool(payload.get("include_image_space", False))
        if not query:
            return {
                "ok": True,
                "text_vec": [],
                "image_vec": [],
                "inference_ms": 0,
                "model_version": settings.model_version,
            }

        text_vec = text_embedder.encode_query(query).tolist()
        image_vec: list[float] = []
        if include_image_space:
            image_vec = siglip2_embedder.encode_query(query).tolist()

        _refresh_loaded_flag()
        trim_process_heap()
        elapsed_ms = max(1, int(round((time.perf_counter() - t0) * 1000)))
        return {
            "ok": True,
            "text_vec": text_vec,
            "image_vec": image_vec,
            "inference_ms": elapsed_ms,
            "model_version": settings.model_version,
        }

    def _handle_recluster(payload: dict[str, Any]) -> dict[str, Any]:
        t0 = time.perf_counter()
        raw_points = payload.get("points") or []
        min_cluster_size = int(payload.get("min_cluster_size") or 3)
        points = [
            ClusterInputPoint(
                item_id=str(p["item_id"]),
                vec=np.asarray(p["vec"], dtype=np.float32),
                title_hint=str(p.get("title_hint") or ""),
            )
            for p in raw_points
            if p.get("vec")
        ]
        clusters = recluster_vectors(points, min_cluster_size=min_cluster_size)
        elapsed_ms = max(1, int(round((time.perf_counter() - t0) * 1000)))
        return {
            "ok": True,
            "clusters": [
                {
                    "cluster_index": c.cluster_index,
                    "suggested_label": c.suggested_label,
                    "item_ids": c.item_ids,
                    "centroid_vec": c.centroid_vec,
                }
                for c in clusters
            ],
            "elapsed_ms": elapsed_ms,
        }

    try:
        conn.send({"ready": True})
        while True:
            try:
                req = conn.recv()
            except EOFError:
                break

            op = req.get("op")
            if op == "shutdown":
                models_loaded_flag.value = False
                models_downloading_flag.value = False
                conn.send({"ok": True})
                with contextlib.suppress(Exception):
                    conn.close()
                # Fast exit lets the Linux kernel unmap all ONNX/OpenCV pages in <5ms
                # instead of spending 1-2s running C++ destructors on memory being freed.
                os._exit(0)
            if op == "ping":
                conn.send({"ok": True, "pid": os.getpid()})
                continue

            try:
                if op == "analyze_batch":
                    resp = _handle_analyze_batch(req["items"])
                elif op == "encode_query":
                    resp = _handle_encode_query(req)
                elif op == "recluster":
                    resp = _handle_recluster(req)
                else:
                    resp = {"ok": False, "error": f"unknown op: {op}"}
            except Exception as exc:
                logger.exception("worker failed handling op=%s", op)
                resp = {"ok": False, "error": str(exc)}

            conn.send(resp)
    finally:
        models_loaded_flag.value = False
        models_downloading_flag.value = False
        with contextlib.suppress(Exception):
            conn.close()
        gc.collect()
