"""把框架层的错误也转成统一应答（code + params），避免界面上出现英文报错。"""

import logging
from http import HTTPStatus

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from starlette.exceptions import HTTPException as StarletteHTTPException

from app import SERVICE_NAME
from app.api.request_context import REQUEST_ID_HEADER, current_request_id
from app.constants.codes import (
    CODE_ENDPOINT_NOT_FOUND,
    CODE_INTERNAL_ERROR,
    CODE_REQUEST_INVALID_BODY,
)

logger = logging.getLogger(__name__)


def register_error_handlers(application: FastAPI) -> None:
    """统一错误应答：只返回语言无关的 code，文案由前端按当前语言翻译。"""
    application.add_exception_handler(RequestValidationError, _handle_invalid_request_body)
    application.add_exception_handler(StarletteHTTPException, _handle_http_exception)
    application.add_exception_handler(Exception, _handle_unexpected_error)


async def _handle_invalid_request_body(
    request: Request, _error: RequestValidationError
) -> JSONResponse:
    """请求体不符合约定（如缺 formula 字段）时，用统一的 code 应答。"""
    return _error_response(HTTPStatus.BAD_REQUEST, CODE_REQUEST_INVALID_BODY, request)


async def _handle_http_exception(
    request: Request, error: StarletteHTTPException
) -> JSONResponse:
    """未知路径 / 不允许的方法也返回统一信封，而不是 FastAPI 默认的 detail。"""
    code = (
        CODE_ENDPOINT_NOT_FOUND
        if error.status_code in {HTTPStatus.NOT_FOUND, HTTPStatus.METHOD_NOT_ALLOWED}
        else CODE_REQUEST_INVALID_BODY
    )
    return _error_response(error.status_code, code, request)


async def _handle_unexpected_error(request: Request, error: Exception) -> JSONResponse:
    """未预期的异常：完整堆栈只写进服务日志，学生看到一句能翻译的提示。"""
    logger.exception("未预期的错误：%s", error)
    return _error_response(HTTPStatus.INTERNAL_SERVER_ERROR, CODE_INTERNAL_ERROR, request)


def _error_response(
    status_code: int, code: str, request: Request | None = None
) -> JSONResponse:
    headers: dict[str, str] = {}
    request_id = getattr(request.state, "request_id", "") if request is not None else ""
    if not request_id:
        request_id = current_request_id()
    if request_id and request_id != "-":
        headers[REQUEST_ID_HEADER] = request_id
    return JSONResponse(
        status_code=status_code,
        content={"service": SERVICE_NAME, "status": "error", "code": code},
        headers=headers,
    )
