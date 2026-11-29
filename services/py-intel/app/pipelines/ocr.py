"""RapidOCR pipeline with mandatory 1600px downsampling safeguard for 2C4G memory safety."""

from __future__ import annotations

import io
from typing import Any

import numpy as np
from PIL import Image, ImageOps


def decode_and_downscale_image(image_bytes: bytes, max_dim: int = 1600) -> Image.Image:
    """Decode raw image bytes to RGB PIL Image and proportionally cap longest edge at max_dim."""
    with Image.open(io.BytesIO(image_bytes)) as raw:
        img = ImageOps.exif_transpose(raw)
        rgb = img.convert("RGB")
        width, height = rgb.size
        longest = max(width, height)
        if longest > max_dim:
            scale = max_dim / float(longest)
            new_w = max(1, int(round(width * scale)))
            new_h = max(1, int(round(height * scale)))
            rgb = rgb.resize((new_w, new_h), Image.Resampling.LANCZOS)
        return rgb


class OCRPipeline:
    """Lazy-initialized RapidOCR (ZH+EN) wrapper running exclusively in worker subprocess."""

    def __init__(self, max_image_dim: int = 1600, intra_threads: int = 2) -> None:
        self._max_image_dim = max_image_dim
        self._intra_threads = intra_threads
        self._engine: Any | None = None

    @property
    def is_loaded(self) -> bool:
        return self._engine is not None

    def _ensure_loaded(self) -> Any:
        if self._engine is None:
            from rapidocr_onnxruntime import RapidOCR

            # Explicitly cap ORT threads (RapidOCR defaults to -1 = all host cores,
            # which bloats RSS and thrashes 2C4G containers).
            self._engine = RapidOCR(
                intra_op_num_threads=self._intra_threads,
                inter_op_num_threads=1,
            )
        return self._engine

    def extract_text(self, image: Image.Image) -> str:
        """Run ZH+EN OCR on a pre-decoded RGB PIL Image (downscaling if > max_image_dim)."""
        width, height = image.size
        longest = max(width, height)
        if longest > self._max_image_dim:
            scale = self._max_image_dim / float(longest)
            image = image.resize(
                (max(1, int(round(width * scale))), max(1, int(round(height * scale)))),
                Image.Resampling.LANCZOS,
            )

        engine = self._ensure_loaded()
        # RapidOCR expects OpenCV BGR uint8 ndarray
        rgb_arr = np.asarray(image, dtype=np.uint8)
        bgr_arr = np.ascontiguousarray(rgb_arr[:, :, ::-1])
        result, _ = engine(bgr_arr)
        if not result:
            return ""
        lines = [str(entry[1]).strip() for entry in result if len(entry) >= 2 and entry[1]]
        return "\n".join(line for line in lines if line)
