"""请求体大小限制：请求体太大时在进入业务逻辑前就拒绝。

FastAPI / Pydantic 默认不限制请求体大小；compute 端口若被直接访问，
超大请求会占用内存。这里用纯 ASGI 中间件包住 receive，既能按
Content-Length 提前拒绝，也能限制分块传输的累计字节数。
"""

import json
from http import HTTPStatus

from starlette.datastructures import Headers
from starlette.types import ASGIApp, Receive, Scope, Send

from app import SERVICE_NAME
from app.constants.codes import CODE_REQUEST_BODY_TOO_LARGE

# 当前请求只有一个很短的 formula 字段，16 KiB 足够；留出 JSON 包装余量。
MAX_REQUEST_BODY_BYTES = 16 * 1024


class BodySizeLimitMiddleware:
    """限制 HTTP 请求体的大小；超限时返回统一的 413 信封。"""

    def __init__(self, app: ASGIApp, max_bytes: int = MAX_REQUEST_BODY_BYTES) -> None:
        self.app = app
        self.max_bytes = max_bytes

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http":
            await self.app(scope, receive, send)
            return

        content_length = _content_length(scope)
        if content_length is not None and content_length > self.max_bytes:
            await self._send_too_large(send)
            return

        received_bytes = 0
        too_large = False
        suppress_response = False

        async def limited_receive() -> dict:
            nonlocal received_bytes, too_large
            message = await receive()
            if message["type"] == "http.request":
                received_bytes += len(message.get("body", b""))
                if received_bytes > self.max_bytes:
                    # 不抛异常：框架可能把读取异常转成英文 400。
                    # 先截断后续 body，让框架尽快结束解析，再由 guarded_send 覆盖成 413。
                    too_large = True
                    return {"type": "http.request", "body": b"", "more_body": False}
            return message

        async def guarded_send(message: dict) -> None:
            nonlocal suppress_response
            if message["type"] == "http.response.start" and too_large:
                await self._send_too_large(send)
                suppress_response = True
                return
            if not suppress_response:
                await send(message)

        await self.app(scope, limited_receive, guarded_send)

    async def _send_too_large(self, send: Send) -> None:
        body = json.dumps(
            {
                "service": SERVICE_NAME,
                "status": "error",
                "code": CODE_REQUEST_BODY_TOO_LARGE,
                "params": {"max_bytes": self.max_bytes},
            }
        ).encode()
        await send(
            {
                "type": "http.response.start",
                "status": HTTPStatus.REQUEST_ENTITY_TOO_LARGE,
                "headers": [
                    (b"content-type", b"application/json"),
                    (b"content-length", str(len(body)).encode()),
                ],
            }
        )
        await send({"type": "http.response.body", "body": body})


def _content_length(scope: Scope) -> int | None:
    raw_value = Headers(scope=scope).get("content-length")
    if raw_value is None:
        return None
    try:
        value = int(raw_value)
    except ValueError:
        return None
    return value if value >= 0 else None
