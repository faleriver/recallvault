"""ONNX Runtime CPU embedding pipelines (multilingual-e5-small 384d + SigLIP 2 768d)."""

from __future__ import annotations

import contextlib
import ctypes
import gc
from collections.abc import Callable
from pathlib import Path
from typing import Any

import numpy as np
from huggingface_hub import hf_hub_download
from PIL import Image

from app.config import Settings

E5_DIM = 384
SIGLIP2_DIM = 768


def trim_process_heap() -> None:
    """Return freed glibc heap pages to Linux OS after ONNX session init or heavy batches."""
    gc.collect()
    with contextlib.suppress(Exception):
        ctypes.CDLL("libc.so.6").malloc_trim(0)


def l2_normalize(vectors: np.ndarray) -> np.ndarray:
    """L2-normalize embeddings along the last axis."""
    norms = np.linalg.norm(vectors, axis=-1, keepdims=True)
    return (vectors / np.clip(norms, 1e-12, None)).astype(np.float32, copy=False)


def _make_ort_session(model_path: str, intra_threads: int) -> Any:
    import onnxruntime as ort

    opts = ort.SessionOptions()
    opts.intra_op_num_threads = intra_threads
    opts.inter_op_num_threads = 1
    # Disable per-session CPU arenas so 6+ ORT sessions (OCR + E5 + SigLIP 2) do not
    # permanently hoard ~600 MB of fragmented initialization buffers on 2C4G hosts.
    opts.enable_cpu_mem_arena = False
    opts.enable_mem_pattern = False
    opts.enable_mem_reuse = True
    opts.add_session_config_entry("session.set_denormal_as_zero", "1")
    # Disable ORT weight prepacking to avoid duplicating quantized 250k-vocab transformer
    # weights in RAM (~600 MB RSS savings on E5 + SigLIP 2 combined).
    opts.add_session_config_entry("session.disable_prepacking", "1")
    session = ort.InferenceSession(
        model_path, sess_options=opts, providers=["CPUExecutionProvider"]
    )
    trim_process_heap()
    return session


def _download_with_hook(
    repo_id: str,
    filename: str,
    cache_dir: Path,
    on_download_state: Callable[[bool], None] | None = None,
) -> str:
    cache_dir.mkdir(parents=True, exist_ok=True)
    # Try local cache first so we don't flip models_downloading unnecessarily when cached.
    try:
        return hf_hub_download(
            repo_id=repo_id,
            filename=filename,
            cache_dir=str(cache_dir),
            local_files_only=True,
        )
    except Exception:
        pass

    if on_download_state is not None:
        on_download_state(True)
    try:
        return hf_hub_download(
            repo_id=repo_id,
            filename=filename,
            cache_dir=str(cache_dir),
        )
    finally:
        if on_download_state is not None:
            on_download_state(False)


class TextEmbedder:
    """384-dim bilingual text embedder (Xenova/multilingual-e5-small quantized ONNX)."""

    def __init__(
        self,
        settings: Settings,
        on_download_state: Callable[[bool], None] | None = None,
    ) -> None:
        self._settings = settings
        self._on_download_state = on_download_state
        self._session: Any | None = None
        self._tokenizer: Any | None = None
        self._has_token_type_ids = False

    @property
    def is_loaded(self) -> bool:
        return self._session is not None

    def _ensure_loaded(self) -> None:
        if self._session is not None:
            return
        import sentencepiece as spm

        model_path = _download_with_hook(
            self._settings.e5_repo,
            self._settings.e5_model_file,
            self._settings.model_cache_dir,
            self._on_download_state,
        )
        sp_path = _download_with_hook(
            self._settings.e5_repo,
            self._settings.e5_sp_model_file,
            self._settings.model_cache_dir,
            self._on_download_state,
        )
        self._session = _make_ort_session(model_path, self._settings.onnx_intra_threads)
        in_names = {i.name for i in self._session.get_inputs()}
        self._has_token_type_ids = "token_type_ids" in in_names
        self._tokenizer = spm.SentencePieceProcessor(model_file=sp_path)

    def _encode_xlmr_ids(self, text: str, max_length: int = 512) -> list[int]:
        """Convert native SentencePiece IDs to XLM-RoBERTa/Fairseq vocab IDs (exact parity).

        XLM-R special tokens: <s>=0, <pad>=1, </s>=2, <unk>=3.
        Normal SentencePiece IDs (sp_id >= 3) shift by +1; sp_id 0 (<unk>) maps to 3.
        """
        assert self._tokenizer is not None
        raw_ids: list[int] = self._tokenizer.encode(text, out_type=int)
        truncated = raw_ids[: max_length - 2]
        mapped = [3 if i == 0 else (i + 1) for i in truncated]
        return [0, *mapped, 2]

    def _encode_prefixed(self, texts: list[str], batch_size: int) -> np.ndarray:
        if not texts:
            return np.empty((0, E5_DIM), dtype=np.float32)
        self._ensure_loaded()
        assert self._session is not None
        assert self._tokenizer is not None

        chunks: list[np.ndarray] = []
        for start in range(0, len(texts), batch_size):
            batch = texts[start : start + batch_size]
            seq_list = [self._encode_xlmr_ids(t, max_length=512) for t in batch]
            max_len = max(len(s) for s in seq_list)
            # XLM-R pad_token_id = 1
            ids = np.full((len(seq_list), max_len), 1, dtype=np.int64)
            mask = np.zeros((len(seq_list), max_len), dtype=np.int64)
            for row, seq in enumerate(seq_list):
                ids[row, : len(seq)] = seq
                mask[row, : len(seq)] = 1
            inputs: dict[str, np.ndarray] = {"input_ids": ids, "attention_mask": mask}
            if self._has_token_type_ids:
                inputs["token_type_ids"] = np.zeros_like(ids)
            out = self._session.run(None, inputs)[0]  # (B, L, 384)
            mask_f = mask[..., None].astype(np.float32)
            pooled = (out * mask_f).sum(axis=1) / np.clip(mask_f.sum(axis=1), 1e-9, None)
            chunks.append(l2_normalize(pooled))
        return np.concatenate(chunks, axis=0)

    def encode_passages(self, texts: list[str]) -> np.ndarray:
        """Encode document/OCR passages with mandatory E5 'passage: ' prefix."""
        prefixed = [f"passage: {t.strip()}" for t in texts]
        return self._encode_prefixed(prefixed, self._settings.text_max_batch)

    def encode_query(self, query: str) -> np.ndarray:
        """Encode a Cmd+K search query with mandatory E5 'query: ' prefix."""
        vecs = self._encode_prefixed([f"query: {query.strip()}"], 1)
        return vecs[0]


class SigLIP2Embedder:
    """768-dim bilingual cross-modal embedder (onnx-community/siglip2-base-patch16-224-ONNX).

    Vision and text towers are loaded independently on demand so Cmd+K queries only load
    text_model_quantized.onnx while ingestion loads vision_model_quantized.onnx.
    """

    def __init__(
        self,
        settings: Settings,
        on_download_state: Callable[[bool], None] | None = None,
    ) -> None:
        if "int8" in settings.siglip2_vision_file:
            raise ValueError(
                "vision_model_int8.onnx is forbidden due to ConvInteger CPU EP incompatibility; "
                "use vision_model_quantized.onnx"
            )
        self._settings = settings
        self._on_download_state = on_download_state
        self._vision_session: Any | None = None
        self._text_session: Any | None = None
        self._tokenizer: Any | None = None
        self._text_has_mask = False

    @property
    def is_loaded(self) -> bool:
        return self._vision_session is not None or self._text_session is not None

    def _ensure_vision_loaded(self) -> None:
        if self._vision_session is not None:
            return
        vision_path = _download_with_hook(
            self._settings.siglip2_repo,
            self._settings.siglip2_vision_file,
            self._settings.model_cache_dir,
            self._on_download_state,
        )
        self._vision_session = _make_ort_session(vision_path, self._settings.onnx_intra_threads)

    def _ensure_text_loaded(self) -> None:
        if self._text_session is not None:
            return
        import sentencepiece as spm

        text_path = _download_with_hook(
            self._settings.siglip2_repo,
            self._settings.siglip2_text_file,
            self._settings.model_cache_dir,
            self._on_download_state,
        )
        sp_path = _download_with_hook(
            self._settings.siglip2_repo,
            self._settings.siglip2_sp_model_file,
            self._settings.model_cache_dir,
            self._on_download_state,
        )
        self._text_session = _make_ort_session(text_path, self._settings.onnx_intra_threads)
        self._text_has_mask = any(
            i.name == "attention_mask" for i in self._text_session.get_inputs()
        )
        self._tokenizer = spm.SentencePieceProcessor(model_file=sp_path)

    @staticmethod
    def _preprocess_image(image: Image.Image) -> np.ndarray:
        resized = image.convert("RGB").resize((224, 224), Image.Resampling.BICUBIC)
        arr = np.asarray(resized, dtype=np.float32) / 255.0
        arr = (arr - 0.5) / 0.5  # SigLIP 2 [-1, 1] normalization
        return np.transpose(arr, (2, 0, 1))  # CHW

    def encode_images(self, images: list[Image.Image]) -> np.ndarray:
        """Encode PIL images in chunks capped at VISION_MAX_BATCH (4) to prevent 2C4G OOM."""
        if not images:
            return np.empty((0, SIGLIP2_DIM), dtype=np.float32)
        self._ensure_vision_loaded()
        assert self._vision_session is not None

        input_name = self._vision_session.get_inputs()[0].name
        batch_size = self._settings.vision_max_batch
        chunks: list[np.ndarray] = []

        for start in range(0, len(images), batch_size):
            batch_imgs = images[start : start + batch_size]
            pixels = np.stack([self._preprocess_image(im) for im in batch_imgs], axis=0)
            outs = self._vision_session.run(None, {input_name: pixels})
            pooled = outs[1] if len(outs) > 1 else outs[0].mean(axis=1)
            chunks.append(l2_normalize(pooled))

        return np.concatenate(chunks, axis=0)

    def encode_query(self, query: str) -> np.ndarray:
        """Encode a Cmd+K query into 768-dim SigLIP 2 cross-modal space."""
        self._ensure_text_loaded()
        assert self._text_session is not None
        assert self._tokenizer is not None

        # SigLIP 2 (Gemma SentencePiece): lowercase prompt, append eos=1, pad to 64 with pad=0.
        raw_ids: list[int] = self._tokenizer.encode(query.strip().lower(), out_type=int)[:63]
        seq = [*raw_ids, 1]
        ids = np.zeros((1, 64), dtype=np.int64)
        ids[0, : len(seq)] = seq
        inputs: dict[str, np.ndarray] = {"input_ids": ids}
        if self._text_has_mask:
            mask = np.zeros((1, 64), dtype=np.int64)
            mask[0, : len(seq)] = 1
            inputs["attention_mask"] = mask
        outs = self._text_session.run(None, inputs)
        pooled = outs[1] if len(outs) > 1 else outs[0].mean(axis=1)
        return l2_normalize(pooled)[0]
