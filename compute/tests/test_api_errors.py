"""接口层应答一致性：健康检查、不支持的物质、未预期异常。

框架层的错误也必须走统一应答，否则界面上会直接出现英文堆栈。
"""

from fastapi import FastAPI
from fastapi.testclient import TestClient

from app.api.errors import register_error_handlers
from app.api.request_context import REQUEST_ID_HEADER, RequestContextMiddleware
from app.constants.codes import (
    CODE_COMPUTE_HEALTHY,
    CODE_ENDPOINT_NOT_FOUND,
    CODE_INTERNAL_ERROR,
    ERROR_COMPOSITION_NOT_SUPPORTED,
)
from app.main import app

client = TestClient(app)


def test_health_returns_language_neutral_code():
    response = client.get("/health")

    assert response.status_code == 200
    payload = response.json()
    assert payload["status"] == "ok"
    assert payload["code"] == CODE_COMPUTE_HEALTHY
    assert payload["service"]
    assert payload["version"]


def test_unsupported_composition_returns_400_with_code():
    response = client.post("/predict", json={"formula": "CaCO3"})

    assert response.status_code == 400
    payload = response.json()
    assert payload["status"] == "error"
    assert payload["code"] == ERROR_COMPOSITION_NOT_SUPPORTED
    assert payload["params"]["formula"] == "CaCO3"


def test_unknown_route_uses_the_unified_envelope():
    response = client.get("/does-not-exist")

    assert response.status_code == 404
    payload = response.json()
    assert payload["status"] == "error"
    assert payload["code"] == CODE_ENDPOINT_NOT_FOUND


def test_method_not_allowed_uses_the_unified_envelope():
    response = client.get("/predict")

    assert response.status_code == 405
    payload = response.json()
    assert payload["status"] == "error"
    assert payload["code"] == CODE_ENDPOINT_NOT_FOUND


def test_unexpected_error_returns_internal_error_code():
    failing_app = FastAPI()
    register_error_handlers(failing_app)

    @failing_app.get("/boom")
    def raise_unexpected_error() -> None:
        raise RuntimeError("假装数据库断了")

    failing_client = TestClient(failing_app, raise_server_exceptions=False)
    response = failing_client.get("/boom")

    assert response.status_code == 500
    payload = response.json()
    assert payload["status"] == "error"
    assert payload["code"] == CODE_INTERNAL_ERROR


def test_unexpected_error_keeps_the_request_id_header():
    failing_app = FastAPI()
    failing_app.add_middleware(RequestContextMiddleware)
    register_error_handlers(failing_app)

    @failing_app.get("/boom")
    def raise_unexpected_error() -> None:
        raise RuntimeError("假装数据库断了")

    failing_client = TestClient(failing_app, raise_server_exceptions=False)
    response = failing_client.get("/boom", headers={REQUEST_ID_HEADER: "web-error-123"})

    assert response.status_code == 500
    assert response.headers[REQUEST_ID_HEADER] == "web-error-123"
