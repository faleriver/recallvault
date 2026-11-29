"""Configuration settings for RecallVault py-intel service."""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

MODEL_VERSION = "e5-small-q8+siglip2-base-q8+rapidocr-1.4"


def _int_env(name: str, default: int, *, minimum: int = 1) -> int:
    raw = os.environ.get(name)
    if raw is None or raw.strip() == "":
        return default
    return max(minimum, int(raw))


@dataclass(frozen=True)
class Settings:
    """Immutable runtime settings loaded from environment variables."""

    grpc_addr: str = "0.0.0.0:50051"
    model_cache_dir: Path = Path("/data/models")
    idle_unload_seconds: int = 600
    onnx_intra_threads: int = 2
    text_max_batch: int = 16
    vision_max_batch: int = 4
    batch_max_wait_ms: int = 15
    max_ocr_image_dim: int = 1600
    max_grpc_msg_bytes: int = 32 * 1024 * 1024
    worker_call_timeout_s: float = 180.0
    reaper_poll_interval_s: float = 5.0
    model_version: str = MODEL_VERSION

    # Verified ONNX model repositories, quantized weights, and native SentencePiece models
    e5_repo: str = "Xenova/multilingual-e5-small"
    e5_model_file: str = "onnx/model_quantized.onnx"
    e5_sp_model_file: str = "sentencepiece.bpe.model"
    siglip2_repo: str = "onnx-community/siglip2-base-patch16-224-ONNX"
    # NEVER use vision_model_int8.onnx (ConvInteger fails on ONNX Runtime CPU EP).
    siglip2_vision_file: str = "onnx/vision_model_quantized.onnx"
    siglip2_text_file: str = "onnx/text_model_quantized.onnx"
    siglip2_sp_model_file: str = "tokenizer.model"

    @classmethod
    def from_env(cls) -> Settings:
        default_text_batch = _int_env("MAX_BATCH_SIZE", 16, minimum=1)
        return cls(
            grpc_addr=os.environ.get("GRPC_ADDR", "0.0.0.0:50051"),
            model_cache_dir=Path(os.environ.get("MODEL_CACHE_DIR", "/data/models")).expanduser(),
            idle_unload_seconds=_int_env("IDLE_UNLOAD_SECONDS", 600, minimum=1),
            onnx_intra_threads=_int_env("ONNX_INTRA_THREADS", 2, minimum=1),
            text_max_batch=_int_env("TEXT_MAX_BATCH", default_text_batch, minimum=1),
            vision_max_batch=_int_env("VISION_MAX_BATCH", 4, minimum=1),
            batch_max_wait_ms=_int_env("BATCH_MAX_WAIT_MS", 15, minimum=1),
            max_ocr_image_dim=_int_env("MAX_OCR_IMAGE_DIM", 1600, minimum=256),
            max_grpc_msg_bytes=_int_env(
                "MAX_GRPC_MSG_BYTES", 32 * 1024 * 1024, minimum=4 * 1024 * 1024
            ),
            worker_call_timeout_s=float(os.environ.get("WORKER_CALL_TIMEOUT_S", "180.0")),
            reaper_poll_interval_s=float(os.environ.get("REAPER_POLL_INTERVAL_S", "5.0")),
        )
