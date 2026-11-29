"""Day-1 ONNX Risk-Frontloading Spike for RecallVault.

Verifies on local CPU:
1. Exact ONNX filenames inside:
   - onnx-community/siglip2-base-patch16-224-ONNX (768-dim bilingual vision + text)
   - Xenova/multilingual-e5-small (384-dim bilingual text)
2. End-to-end inference with onnxruntime CPUExecutionProvider (confirming NO ConvInteger failures):
   - RapidOCR on a generated bilingual screenshot
   - multilingual-e5-small with "passage: " / "query: " prefixes
   - SigLIP 2 vision_model_quantized.onnx + quantized text encoder (768-dim EN & ZH text->image)
3. Peak RSS vs post-unload RSS via isolated multiprocessing(spawn) worker subprocess.
"""

from __future__ import annotations

import io
import multiprocessing as mp
import os
import time
from pathlib import Path
from typing import Any

import numpy as np
import psutil
from huggingface_hub import HfApi, hf_hub_download
from PIL import Image, ImageDraw

SIGLIP2_REPO = "onnx-community/siglip2-base-patch16-224-ONNX"
E5_REPO = "Xenova/multilingual-e5-small"
CACHE_DIR = Path(os.environ.get("MODEL_CACHE_DIR", ".cache/models")).resolve()


def rss_mb(pid: int | None = None) -> float:
    proc = psutil.Process(pid or os.getpid())
    return proc.memory_info().rss / (1024 * 1024)


def list_onnx_files(repo_id: str) -> list[str]:
    api = HfApi()
    files = api.list_repo_files(repo_id=repo_id)
    return sorted(f for f in files if f.endswith((".onnx", ".json", ".model", ".txt")))


def make_test_images() -> tuple[bytes, bytes]:
    """Generate two distinct synthetic images: a red terminal error box & a blue sky circle."""
    img_err = Image.new("RGB", (640, 360), color=(24, 24, 30))
    draw = ImageDraw.Draw(img_err)
    draw.rectangle([20, 20, 620, 340], outline=(230, 60, 60), width=6)
    draw.text((48, 80), "ERROR: ECONNREFUSED 127.0.0.1:5432", fill=(255, 110, 110))
    draw.text((48, 140), "PostgreSQL connection timeout", fill=(240, 240, 240))
    buf1 = io.BytesIO()
    img_err.save(buf1, format="JPEG", quality=90)

    img_sun = Image.new("RGB", (640, 360), color=(70, 150, 240))
    draw2 = ImageDraw.Draw(img_sun)
    draw2.ellipse([240, 80, 400, 240], fill=(255, 220, 40))
    draw2.rectangle([0, 270, 640, 360], fill=(60, 170, 80))
    buf2 = io.BytesIO()
    img_sun.save(buf2, format="JPEG", quality=90)

    return buf1.getvalue(), buf2.getvalue()


def l2_norm(v: np.ndarray) -> np.ndarray:
    norm = np.linalg.norm(v, axis=-1, keepdims=True)
    return v / np.clip(norm, 1e-12, None)


def _worker_spike(conn: Any) -> None:
    import onnxruntime as ort
    from rapidocr_onnxruntime import RapidOCR
    from tokenizers import Tokenizer

    CACHE_DIR.mkdir(parents=True, exist_ok=True)
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = int(os.environ.get("ONNX_INTRA_THREADS", "2"))
    opts.inter_op_num_threads = 1
    opts.enable_mem_pattern = True
    opts.add_session_config_entry("session.set_denormal_as_zero", "1")
    providers = [("CPUExecutionProvider", {"arena_extend_strategy": "kSameAsRequested"})]

    report: dict[str, Any] = {"rss_start_mb": round(rss_mb(), 1)}

    # 1. Inspect repo files
    siglip_files = list_onnx_files(SIGLIP2_REPO)
    e5_files = list_onnx_files(E5_REPO)
    report["siglip2_onnx_files"] = [f for f in siglip_files if f.endswith(".onnx")]
    report["e5_onnx_files"] = [f for f in e5_files if f.endswith(".onnx")]

    # Pick vision_model_quantized.onnx (NEVER vision_model_int8.onnx!)
    vision_file = (
        "onnx/vision_model_quantized.onnx"
        if "onnx/vision_model_quantized.onnx" in siglip_files
        else next(f for f in siglip_files if "vision" in f and "quantized" in f)
    )
    text_file = (
        "onnx/text_model_quantized.onnx"
        if "onnx/text_model_quantized.onnx" in siglip_files
        else next(f for f in siglip_files if "text" in f and ("quantized" in f or "q4" in f))
    )
    e5_file = (
        "onnx/model_quantized.onnx"
        if "onnx/model_quantized.onnx" in e5_files
        else next(f for f in e5_files if f.endswith(".onnx"))
    )

    report["selected"] = {"siglip_vision": vision_file, "siglip_text": text_file, "e5": e5_file}

    # Download weights & tokenizers
    t0 = time.perf_counter()
    siglip_vision_path = hf_hub_download(SIGLIP2_REPO, vision_file, cache_dir=str(CACHE_DIR))
    siglip_text_path = hf_hub_download(SIGLIP2_REPO, text_file, cache_dir=str(CACHE_DIR))
    siglip_tok_path = hf_hub_download(SIGLIP2_REPO, "tokenizer.json", cache_dir=str(CACHE_DIR))
    e5_model_path = hf_hub_download(E5_REPO, e5_file, cache_dir=str(CACHE_DIR))
    e5_tok_path = hf_hub_download(E5_REPO, "tokenizer.json", cache_dir=str(CACHE_DIR))
    report["download_s"] = round(time.perf_counter() - t0, 2)

    # 2. Load RapidOCR + run OCR
    t_ocr = time.perf_counter()
    ocr = RapidOCR()
    img_err_bytes, img_sun_bytes = make_test_images()
    ocr_res, _ = ocr(img_err_bytes)
    ocr_text = " ".join(line[1] for line in (ocr_res or []))
    report["ocr_ms"] = round((time.perf_counter() - t_ocr) * 1000, 1)
    report["ocr_text"] = ocr_text
    report["rss_after_ocr_mb"] = round(rss_mb(), 1)

    # 3. Load multilingual-e5-small
    e5_sess = ort.InferenceSession(e5_model_path, sess_options=opts, providers=providers)
    e5_tok = Tokenizer.from_file(e5_tok_path)
    e5_tok.enable_truncation(max_length=512)
    e5_tok.enable_padding()

    def encode_e5(texts: list[str]) -> np.ndarray:
        encs = e5_tok.encode_batch(texts)
        ids = np.array([e.ids for e in encs], dtype=np.int64)
        mask = np.array([e.attention_mask for e in encs], dtype=np.int64)
        inputs = {"input_ids": ids, "attention_mask": mask}
        in_names = {i.name for i in e5_sess.get_inputs()}
        if "token_type_ids" in in_names:
            inputs["token_type_ids"] = np.zeros_like(ids)
        out = e5_sess.run(None, inputs)[0]  # (B, L, 384)
        mask_f = mask[..., None].astype(np.float32)
        pooled = (out * mask_f).sum(axis=1) / np.clip(mask_f.sum(axis=1), 1e-9, None)
        return l2_norm(pooled)

    t_e5 = time.perf_counter()
    e5_vecs = encode_e5(
        [
            "query: database connection refused error",
            "query: 数据库连接被拒绝报错",
            "passage: ERROR: ECONNREFUSED 127.0.0.1:5432 PostgreSQL connection timeout",
            "passage: sunny blue sky with yellow sun and green grass",
        ]
    )
    report["e5_ms"] = round((time.perf_counter() - t_e5) * 1000, 1)
    report["e5_dim"] = int(e5_vecs.shape[-1])
    report["e5_sim_en_to_err"] = round(float(e5_vecs[0] @ e5_vecs[2]), 4)
    report["e5_sim_zh_to_err"] = round(float(e5_vecs[1] @ e5_vecs[2]), 4)
    report["e5_sim_zh_to_sun"] = round(float(e5_vecs[1] @ e5_vecs[3]), 4)
    report["rss_after_e5_mb"] = round(rss_mb(), 1)

    # 4. Load SigLIP 2 vision + text
    vis_sess = ort.InferenceSession(siglip_vision_path, sess_options=opts, providers=providers)
    txt_sess = ort.InferenceSession(siglip_text_path, sess_options=opts, providers=providers)
    sig_tok = Tokenizer.from_file(siglip_tok_path)
    sig_tok.enable_truncation(max_length=64)
    sig_tok.enable_padding(length=64, pad_id=0)

    report["siglip_vision_inputs"] = [(i.name, i.shape, i.type) for i in vis_sess.get_inputs()]
    report["siglip_vision_outputs"] = [(o.name, o.shape) for o in vis_sess.get_outputs()]
    report["siglip_text_inputs"] = [(i.name, i.shape, i.type) for i in txt_sess.get_inputs()]
    report["siglip_text_outputs"] = [(o.name, o.shape) for o in txt_sess.get_outputs()]

    def prep_image(raw: bytes) -> np.ndarray:
        im = Image.open(io.BytesIO(raw)).convert("RGB").resize((224, 224), Image.Resampling.BICUBIC)
        arr = np.asarray(im, dtype=np.float32) / 255.0
        arr = (arr - 0.5) / 0.5  # SigLIP standard rescale [-1, 1]
        return np.transpose(arr, (2, 0, 1))  # CHW

    t_vis = time.perf_counter()
    pixels = np.stack([prep_image(img_err_bytes), prep_image(img_sun_bytes)], axis=0)
    vis_outs = vis_sess.run(None, {vis_sess.get_inputs()[0].name: pixels})
    # SigLIP ONNX typically returns [last_hidden_state, pooler_output]
    vis_emb = l2_norm(vis_outs[1] if len(vis_outs) > 1 else vis_outs[0].mean(axis=1))
    report["siglip_vision_2img_ms"] = round((time.perf_counter() - t_vis) * 1000, 1)

    t_txt = time.perf_counter()
    # SigLIP 2 prefers lowercase prompts
    queries = [
        "dark terminal error screenshot with red border",
        "蓝天黄太阳绿草地",
    ]
    encs = sig_tok.encode_batch([q.lower() for q in queries])
    txt_ids = np.array([e.ids for e in encs], dtype=np.int64)
    txt_inputs: dict[str, Any] = {"input_ids": txt_ids}
    txt_in_names = {i.name for i in txt_sess.get_inputs()}
    if "attention_mask" in txt_in_names:
        txt_inputs["attention_mask"] = np.array([e.attention_mask for e in encs], dtype=np.int64)
    txt_outs = txt_sess.run(None, txt_inputs)
    txt_emb = l2_norm(txt_outs[1] if len(txt_outs) > 1 else txt_outs[0].mean(axis=1))
    report["siglip_text_2q_ms"] = round((time.perf_counter() - t_txt) * 1000, 1)

    report["siglip_dim"] = int(vis_emb.shape[-1])
    report["siglip_en_err_vs_sun"] = [
        round(float(txt_emb[0] @ vis_emb[0]), 4),
        round(float(txt_emb[0] @ vis_emb[1]), 4),
    ]
    report["siglip_zh_sun_vs_err"] = [
        round(float(txt_emb[1] @ vis_emb[1]), 4),
        round(float(txt_emb[1] @ vis_emb[0]), 4),
    ]
    report["rss_peak_worker_mb"] = round(rss_mb(), 1)

    conn.send(report)
    conn.close()


def main() -> None:
    import json

    parent_start = round(rss_mb(), 1)
    ctx = mp.get_context("spawn")
    parent_conn, child_conn = ctx.Pipe(duplex=False)
    proc = ctx.Process(target=_worker_spike, args=(child_conn,))
    proc.start()
    child_conn.close()
    report = parent_conn.recv()
    proc.join(timeout=30)
    parent_after_unload = round(rss_mb(), 1)

    summary = {
        "parent_rss_before_mb": parent_start,
        "parent_rss_after_worker_exit_mb": parent_after_unload,
        "worker_report": report,
    }
    print(json.dumps(summary, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
