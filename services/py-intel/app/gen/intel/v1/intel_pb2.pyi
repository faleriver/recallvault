from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class AnalyzeItemInput(_message.Message):
    __slots__ = ("item_id", "kind", "image_bytes", "text_content", "run_ocr")
    ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    IMAGE_BYTES_FIELD_NUMBER: _ClassVar[int]
    TEXT_CONTENT_FIELD_NUMBER: _ClassVar[int]
    RUN_OCR_FIELD_NUMBER: _ClassVar[int]
    item_id: str
    kind: str
    image_bytes: bytes
    text_content: str
    run_ocr: bool
    def __init__(self, item_id: _Optional[str] = ..., kind: _Optional[str] = ..., image_bytes: _Optional[bytes] = ..., text_content: _Optional[str] = ..., run_ocr: _Optional[bool] = ...) -> None: ...

class AnalyzeBatchRequest(_message.Message):
    __slots__ = ("items",)
    ITEMS_FIELD_NUMBER: _ClassVar[int]
    items: _containers.RepeatedCompositeFieldContainer[AnalyzeItemInput]
    def __init__(self, items: _Optional[_Iterable[_Union[AnalyzeItemInput, _Mapping]]] = ...) -> None: ...

class AnalyzeItemResult(_message.Message):
    __slots__ = ("item_id", "ocr_text", "text_vec", "image_vec", "model_version", "inference_ms", "error_message")
    ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    OCR_TEXT_FIELD_NUMBER: _ClassVar[int]
    TEXT_VEC_FIELD_NUMBER: _ClassVar[int]
    IMAGE_VEC_FIELD_NUMBER: _ClassVar[int]
    MODEL_VERSION_FIELD_NUMBER: _ClassVar[int]
    INFERENCE_MS_FIELD_NUMBER: _ClassVar[int]
    ERROR_MESSAGE_FIELD_NUMBER: _ClassVar[int]
    item_id: str
    ocr_text: str
    text_vec: _containers.RepeatedScalarFieldContainer[float]
    image_vec: _containers.RepeatedScalarFieldContainer[float]
    model_version: str
    inference_ms: int
    error_message: str
    def __init__(self, item_id: _Optional[str] = ..., ocr_text: _Optional[str] = ..., text_vec: _Optional[_Iterable[float]] = ..., image_vec: _Optional[_Iterable[float]] = ..., model_version: _Optional[str] = ..., inference_ms: _Optional[int] = ..., error_message: _Optional[str] = ...) -> None: ...

class AnalyzeBatchResponse(_message.Message):
    __slots__ = ("results",)
    RESULTS_FIELD_NUMBER: _ClassVar[int]
    results: _containers.RepeatedCompositeFieldContainer[AnalyzeItemResult]
    def __init__(self, results: _Optional[_Iterable[_Union[AnalyzeItemResult, _Mapping]]] = ...) -> None: ...

class EncodeQueryRequest(_message.Message):
    __slots__ = ("query", "include_image_space")
    QUERY_FIELD_NUMBER: _ClassVar[int]
    INCLUDE_IMAGE_SPACE_FIELD_NUMBER: _ClassVar[int]
    query: str
    include_image_space: bool
    def __init__(self, query: _Optional[str] = ..., include_image_space: _Optional[bool] = ...) -> None: ...

class EncodeQueryResponse(_message.Message):
    __slots__ = ("text_vec", "image_vec", "inference_ms", "model_version")
    TEXT_VEC_FIELD_NUMBER: _ClassVar[int]
    IMAGE_VEC_FIELD_NUMBER: _ClassVar[int]
    INFERENCE_MS_FIELD_NUMBER: _ClassVar[int]
    MODEL_VERSION_FIELD_NUMBER: _ClassVar[int]
    text_vec: _containers.RepeatedScalarFieldContainer[float]
    image_vec: _containers.RepeatedScalarFieldContainer[float]
    inference_ms: int
    model_version: str
    def __init__(self, text_vec: _Optional[_Iterable[float]] = ..., image_vec: _Optional[_Iterable[float]] = ..., inference_ms: _Optional[int] = ..., model_version: _Optional[str] = ...) -> None: ...

class VectorPoint(_message.Message):
    __slots__ = ("item_id", "vec", "title_hint")
    ITEM_ID_FIELD_NUMBER: _ClassVar[int]
    VEC_FIELD_NUMBER: _ClassVar[int]
    TITLE_HINT_FIELD_NUMBER: _ClassVar[int]
    item_id: str
    vec: _containers.RepeatedScalarFieldContainer[float]
    title_hint: str
    def __init__(self, item_id: _Optional[str] = ..., vec: _Optional[_Iterable[float]] = ..., title_hint: _Optional[str] = ...) -> None: ...

class ReclusterItemsRequest(_message.Message):
    __slots__ = ("points", "min_cluster_size")
    POINTS_FIELD_NUMBER: _ClassVar[int]
    MIN_CLUSTER_SIZE_FIELD_NUMBER: _ClassVar[int]
    points: _containers.RepeatedCompositeFieldContainer[VectorPoint]
    min_cluster_size: int
    def __init__(self, points: _Optional[_Iterable[_Union[VectorPoint, _Mapping]]] = ..., min_cluster_size: _Optional[int] = ...) -> None: ...

class ClusterAssignment(_message.Message):
    __slots__ = ("cluster_index", "suggested_label", "item_ids", "centroid_vec")
    CLUSTER_INDEX_FIELD_NUMBER: _ClassVar[int]
    SUGGESTED_LABEL_FIELD_NUMBER: _ClassVar[int]
    ITEM_IDS_FIELD_NUMBER: _ClassVar[int]
    CENTROID_VEC_FIELD_NUMBER: _ClassVar[int]
    cluster_index: int
    suggested_label: str
    item_ids: _containers.RepeatedScalarFieldContainer[str]
    centroid_vec: _containers.RepeatedScalarFieldContainer[float]
    def __init__(self, cluster_index: _Optional[int] = ..., suggested_label: _Optional[str] = ..., item_ids: _Optional[_Iterable[str]] = ..., centroid_vec: _Optional[_Iterable[float]] = ...) -> None: ...

class ReclusterItemsResponse(_message.Message):
    __slots__ = ("clusters",)
    CLUSTERS_FIELD_NUMBER: _ClassVar[int]
    clusters: _containers.RepeatedCompositeFieldContainer[ClusterAssignment]
    def __init__(self, clusters: _Optional[_Iterable[_Union[ClusterAssignment, _Mapping]]] = ...) -> None: ...

class GetWorkerTelemetryRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class GetWorkerTelemetryResponse(_message.Message):
    __slots__ = ("rss_memory_bytes", "models_loaded", "models_downloading", "pending_batch_size", "avg_inference_ms", "model_version", "idle_seconds")
    RSS_MEMORY_BYTES_FIELD_NUMBER: _ClassVar[int]
    MODELS_LOADED_FIELD_NUMBER: _ClassVar[int]
    MODELS_DOWNLOADING_FIELD_NUMBER: _ClassVar[int]
    PENDING_BATCH_SIZE_FIELD_NUMBER: _ClassVar[int]
    AVG_INFERENCE_MS_FIELD_NUMBER: _ClassVar[int]
    MODEL_VERSION_FIELD_NUMBER: _ClassVar[int]
    IDLE_SECONDS_FIELD_NUMBER: _ClassVar[int]
    rss_memory_bytes: int
    models_loaded: bool
    models_downloading: bool
    pending_batch_size: int
    avg_inference_ms: float
    model_version: str
    idle_seconds: int
    def __init__(self, rss_memory_bytes: _Optional[int] = ..., models_loaded: _Optional[bool] = ..., models_downloading: _Optional[bool] = ..., pending_batch_size: _Optional[int] = ..., avg_inference_ms: _Optional[float] = ..., model_version: _Optional[str] = ..., idle_seconds: _Optional[int] = ...) -> None: ...
