"""请求体大小限制：超大请求在进入预测逻辑前返回统一的 413。"""

from fastapi.testclient import TestClient

from app.api.body_limit import MAX_REQUEST_BODY_BYTES
from app.api.request_context import REQUEST_ID_HEADER
from app.constants.codes import CODE_REQUEST_BODY_TOO_LARGE
from app.main import app

client = TestClient(app)


def test_oversized_request_body_is_rejected():
    response = client.post(
        "/predict",
        content=b"x" * (MAX_REQUEST_BODY_BYTES + 1),
        headers={REQUEST_ID_HEADER: "web-large-body"},
    )

    assert response.status_code == 413
    payload = response.json()
    assert payload["status"] == "error"
    assert payload["code"] == CODE_REQUEST_BODY_TOO_LARGE
    assert payload["params"]["max_bytes"] == MAX_REQUEST_BODY_BYTES
    assert response.headers[REQUEST_ID_HEADER] == "web-large-body"


def test_chunked_oversized_request_body_is_rejected():
    def body_chunks():
        for _ in range(5):
            yield b"x" * (MAX_REQUEST_BODY_BYTES // 4)

    response = client.post(
        "/predict",
        content=body_chunks(),
        headers={REQUEST_ID_HEADER: "web-chunked-body"},
    )

    assert response.status_code == 413
    assert response.json()["code"] == CODE_REQUEST_BODY_TOO_LARGE
    assert response.headers[REQUEST_ID_HEADER] == "web-chunked-body"
