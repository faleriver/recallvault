FROM ghcr.io/astral-sh/uv:0.6.14 AS uv_bin

# Stage 1: Resolve and install pure-CPU Python 3.12 dependencies into /app/.venv
FROM python:3.12-slim AS builder

COPY --from=uv_bin /uv /usr/local/bin/uv

ENV UV_COMPILE_BYTECODE=0 \
    UV_LINK_MODE=copy \
    UV_PYTHON_DOWNLOADS=never

WORKDIR /app

COPY pyproject.toml uv.lock .python-version ./
RUN --mount=type=cache,target=/root/.cache/uv \
    apt-get update \
    && apt-get install -y --no-install-recommends binutils \
    && rm -rf /var/lib/apt/lists/* \
    && uv sync --frozen --no-dev --no-install-project \
    && find /app/.venv -type d \( -name "__pycache__" -o -name "tests" -o -name "test" \) -prune -exec rm -rf {} + \
    && find /app/.venv -type f \( -name "*.a" -o -name "*.pyc" -o -name "*.pyo" \) -delete \
    && find /app/.venv -type f -name "*.so*" -exec strip --strip-unneeded {} + 2>/dev/null || true

# Stage 2: Minimal runtime image (zero torch, zero baked model weights, zero duplicate chown layer)
FROM python:3.12-slim AS runtime

RUN apt-get update \
    && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 recall \
    && mkdir -p /data/models \
    && chown 10001:10001 /data/models

WORKDIR /app

# Keep /app/.venv root-owned & read-only to avoid duplicating the entire venv layer via chown -R
COPY --from=builder /app/.venv /app/.venv
COPY app ./app

ENV PATH="/app/.venv/bin:$PATH" \
    PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    MALLOC_ARENA_MAX=2 \
    GRPC_ADDR="0.0.0.0:50051" \
    MODEL_CACHE_DIR="/data/models" \
    IDLE_UNLOAD_SECONDS="600" \
    ONNX_INTRA_THREADS="2" \
    TEXT_MAX_BATCH="16" \
    VISION_MAX_BATCH="4" \
    MAX_OCR_IMAGE_DIM="1600"

USER recall

# Internal-only gRPC port (NEVER publish publicly on host)
EXPOSE 50051

CMD ["python", "-m", "app.grpc_server"]
