"""Optional zero-overhead OpenTelemetry tracing for py-intel gRPC RPCs.

When OTEL_EXPORTER_OTLP_ENDPOINT is unset, OpenTelemetry SDK modules are never
imported so the default 2C4G single-node container pays 0 MB RAM overhead.
"""

from __future__ import annotations

import logging
import os
from collections.abc import Iterator
from contextlib import contextmanager
from typing import Any

logger = logging.getLogger("py_intel.otel")

_ENABLED = False
_TRACER: Any = None
_PROVIDER: Any = None
_PROPAGATE: Any = None
_SPAN_KIND_SERVER: Any = None


def is_enabled() -> bool:
    return _ENABLED


def init_tracing(service_name: str | None = None) -> bool:
    """Lazily initialize OTLP/HTTP trace export only when OTEL_EXPORTER_OTLP_ENDPOINT is set."""
    global _ENABLED, _TRACER, _PROVIDER, _PROPAGATE, _SPAN_KIND_SERVER

    endpoint = os.getenv("OTEL_EXPORTER_OTLP_ENDPOINT", "").strip()
    if not endpoint:
        _ENABLED = False
        return False

    svc = service_name or os.getenv("OTEL_SERVICE_NAME", "recallvault-py-intel").strip()
    traces_url = endpoint.rstrip("/")
    if not traces_url.endswith("/v1/traces"):
        traces_url = f"{traces_url}/v1/traces"

    from opentelemetry import propagate, trace
    from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
    from opentelemetry.sdk.resources import Resource
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import BatchSpanProcessor

    provider = TracerProvider(resource=Resource.create({"service.name": svc}))
    exporter = OTLPSpanExporter(endpoint=traces_url)
    provider.add_span_processor(BatchSpanProcessor(exporter))
    trace.set_tracer_provider(provider)

    _PROVIDER = provider
    _TRACER = trace.get_tracer("recallvault/py-intel")
    _PROPAGATE = propagate
    _SPAN_KIND_SERVER = trace.SpanKind.SERVER
    _ENABLED = True
    logger.info("OpenTelemetry OTLP tracing enabled (service=%s, endpoint=%s)", svc, traces_url)
    return True


def shutdown_tracing() -> None:
    """Flush and shut down the active TracerProvider if tracing was enabled."""
    global _ENABLED, _PROVIDER
    if _PROVIDER is not None:
        try:
            _PROVIDER.shutdown()
        except Exception as exc:  # pragma: no cover - best-effort shutdown
            logger.warning("OTel shutdown error: %s", exc)
        _PROVIDER = None
    _ENABLED = False


def extract_metadata_carrier(grpc_context: Any) -> dict[str, str]:
    """Convert grpc.aio.ServicerContext invocation metadata into a lowercase W3C carrier."""
    if grpc_context is None:
        return {}
    carrier: dict[str, str] = {}
    try:
        meta = grpc_context.invocation_metadata()
    except Exception:
        return {}
    if not meta:
        return {}
    for item in meta:
        try:
            key, value = item
        except (TypeError, ValueError):
            key = getattr(item, "key", "")
            value = getattr(item, "value", "")
        if isinstance(key, str) and isinstance(value, str):
            carrier[key.lower()] = value
    return carrier


@contextmanager
def grpc_span(
    span_name: str,
    grpc_context: Any,
    attributes: dict[str, Any] | None = None,
) -> Iterator[Any]:
    """Wrap an async gRPC handler in a SERVER span linked to incoming W3C traceparent metadata."""
    if not _ENABLED or _TRACER is None or _PROPAGATE is None:
        yield None
        return

    carrier = extract_metadata_carrier(grpc_context)
    parent_ctx = _PROPAGATE.extract(carrier)
    with _TRACER.start_as_current_span(
        span_name,
        context=parent_ctx,
        kind=_SPAN_KIND_SERVER,
        attributes=attributes or {},
    ) as span:
        yield span
