"""Smoke tests verifying py-intel package & protobuf contract imports."""

from app.gen.intel.v1 import intel_pb2, intel_pb2_grpc


def test_proto_contract_smoke() -> None:
    req = intel_pb2.EncodeQueryRequest(query="database timeout", include_image_space=True)
    assert req.query == "database timeout"
    assert req.include_image_space is True
    assert hasattr(intel_pb2_grpc, "IntelligenceServiceServicer")
