import asyncio
import hmac
import json
import logging
from collections.abc import AsyncIterator, Callable
from contextlib import AbstractAsyncContextManager
from functools import lru_cache
from typing import Any

from fastapi import Depends, FastAPI, Request, Response
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse, StreamingResponse
from starlette.types import ASGIApp, Receive, Scope, Send

from app.api.negotiate import SSE, choose_format
from app.config import Settings, get_settings
from app.llm.base import LLMClient
from app.llm.factory import LLMNotConfigured, build_llm
from app.logging import setup_logging
from app.mcp_client.base import McpConnectionError, ToolGateway
from app.mcp_client.client import McpToolGateway
from app.orchestrator.loop import USER_MESSAGES, Emit, run_agent
from app.rag.index import KnowledgeBase
from app.schemas import AgentError, ChatRequest, ChatResponse, ErrorResponse

log = logging.getLogger(__name__)

MAX_BODY_BYTES = 1 << 20  # 1 MiB, agent-api.yaml#PayloadTooLarge

DISCONNECT_POLL_S = 0.5  # как часто в JSON-режиме проверяем, не оборвал ли Go соединение

GatewayFactory = Callable[[str], AbstractAsyncContextManager[ToolGateway]]


def get_llm(settings: Settings = Depends(get_settings)) -> LLMClient:
    return build_llm(settings)


@lru_cache
def get_kb() -> KnowledgeBase:
    return KnowledgeBase.from_file()


def get_gateway_factory(settings: Settings = Depends(get_settings)) -> GatewayFactory:
    def open_gateway(run_token: str) -> McpToolGateway:
        # Новый клиент на каждое сообщение: токен не живёт в общем состоянии.
        return McpToolGateway(settings.backend_mcp_url, run_token, settings.mcp_timeout_s)

    return open_gateway


def error_response(
    status: int, code: str, message: str, retryable: bool = False, request_id: str | None = None
) -> JSONResponse:
    body = ErrorResponse(
        request_id=request_id, error=AgentError(code=code, retryable=retryable, message=message)
    )
    headers = {"WWW-Authenticate": "Bearer"} if status == 401 else None
    return JSONResponse(body.model_dump(), status_code=status, headers=headers)


def _bearer_ok(header: str, expected: str) -> bool:
    scheme, _, token = header.partition(" ")
    if scheme.lower() != "bearer":
        return False
    return hmac.compare_digest(token.strip().encode(), expected.encode())


class ServiceAuthMiddleware:
    """Служебная авторизация Go -> Agent. Раньше разбора тела: без секрета ни 422, ни 413.

    Чистый ASGI, а не @app.middleware("http"): BaseHTTPMiddleware ломает request.is_disconnected(),
    а по нему в JSON-режиме отменяется цикл при обрыве соединения.
    """

    def __init__(self, app: ASGIApp):
        self.app = app

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http" or scope["path"] != "/chat":
            await self.app(scope, receive, send)
            return
        headers = {k.decode("latin-1"): v.decode("latin-1") for k, v in scope["headers"]}
        denied = self._check(scope["app"], headers)
        if denied is not None:
            await denied(scope, receive, send)
            return
        await self.app(scope, receive, send)

    @staticmethod
    def _check(app: FastAPI, headers: dict[str, str]) -> JSONResponse | None:
        settings = app.dependency_overrides.get(get_settings, get_settings)()
        secret = settings.agent_service_token.get_secret_value()
        if not secret:
            log.error("AGENT_SERVICE_TOKEN не задан: /chat закрыт")
            return error_response(503, "agent_unavailable", "Агент не настроен.", retryable=True)
        if not _bearer_ok(headers.get("authorization", ""), secret):
            return error_response(401, "unauthorized", "Нет или неверна служебная авторизация.")
        length = headers.get("content-length", "")
        if length.isdigit() and int(length) > MAX_BODY_BYTES:
            return error_response(413, "payload_too_large", "Тело запроса больше 1 MiB.")
        if choose_format(headers.get("accept")) is None:
            return error_response(
                406, "not_acceptable", "Поддерживаются application/json и text/event-stream."
            )
        return None


def create_app() -> FastAPI:
    setup_logging()
    app = FastAPI(title="AI-buddy agent")

    app.add_middleware(ServiceAuthMiddleware)

    @app.exception_handler(RequestValidationError)
    async def invalid_request(_: Request, exc: RequestValidationError) -> JSONResponse:
        # Только путь и тип ошибки: pydantic кладёт во вход всё тело, включая run_token.
        errors = exc.errors()
        request_id = None
        if isinstance(exc.body, dict) and isinstance(exc.body.get("request_id"), str):
            request_id = exc.body["request_id"] or None
        if any(e["type"] == "json_invalid" for e in errors):
            return error_response(400, "invalid_json", "Некорректный JSON.")
        where = "; ".join(
            f"{'.'.join(str(p) for p in e['loc'][1:]) or 'body'}: {e['type']}" for e in errors
        )
        return error_response(
            422,
            "invalid_request",
            f"Запрос не соответствует контракту ({where}).",
            request_id=request_id,
        )

    @app.exception_handler(LLMNotConfigured)
    async def llm_not_configured(_: Request, exc: LLMNotConfigured) -> JSONResponse:
        log.error("LLM-провайдер не настроен: %s", exc)
        return error_response(503, "agent_unavailable", "Агент не настроен.", retryable=True)

    @app.exception_handler(Exception)
    async def internal_error(_: Request, exc: Exception) -> JSONResponse:
        log.error("Unhandled error: %s", type(exc).__name__)
        return error_response(500, "internal_error", "Внутренняя ошибка агента.")

    @app.get("/health")
    async def health() -> dict[str, str]:
        return {"status": "ok"}

    async def process(
        request: ChatRequest,
        llm: LLMClient,
        open_gateway: GatewayFactory,
        settings: Settings,
        kb: KnowledgeBase,
        emit: Emit | None = None,
    ) -> ChatResponse:
        token = request.execution_context.run_token.get_secret_value()
        try:
            async with open_gateway(token) as gateway:
                return await run_agent(request, llm, gateway, settings, kb, emit)
        except McpConnectionError:
            message = USER_MESSAGES["tool_error"]
            return ChatResponse(
                request_id=request.request_id,
                reply=message,
                error=AgentError(code="tool_error", retryable=False, message=message),
            )

    def sse_frame(event: str, data: dict[str, Any]) -> str:
        return f"event: {event}\ndata: {json.dumps(data, ensure_ascii=False)}\n\n"

    async def sse_stream(
        request: ChatRequest,
        llm: LLMClient,
        open_gateway: GatewayFactory,
        settings: Settings,
        kb: KnowledgeBase,
    ) -> AsyncIterator[str]:
        queue: asyncio.Queue[tuple[str, dict[str, Any]]] = asyncio.Queue()

        async def emit(event: str, data: dict[str, Any]) -> None:
            await queue.put((event, data))

        async def work() -> None:
            try:
                resp = await process(request, llm, open_gateway, settings, kb, emit)
                await queue.put(("final", resp.model_dump(mode="json")))
            except Exception as exc:
                log.error("Unhandled error in stream: %s", type(exc).__name__)
                err = AgentError(
                    code="internal_error", retryable=False, message="Внутренняя ошибка агента."
                )
                body = ErrorResponse(request_id=request.request_id, error=err)
                await queue.put(("error", body.model_dump()))

        task = asyncio.create_task(work())
        try:
            yield sse_frame(
                "status", {"version": "1", "request_id": request.request_id, "stage": "accepted"}
            )
            while True:
                try:
                    event, data = await asyncio.wait_for(queue.get(), settings.sse_heartbeat_s)
                except TimeoutError:
                    yield ": ping\n\n"
                    continue
                yield sse_frame(event, data)
                if event in ("final", "error"):
                    return
        finally:
            # Обрыв клиента или конец потока: цикл отменяется, MCP-клиент закрывается.
            task.cancel()

    @app.post("/chat", response_model=None)
    async def chat(
        request: ChatRequest,
        http: Request,
        llm: LLMClient = Depends(get_llm),
        open_gateway: GatewayFactory = Depends(get_gateway_factory),
        settings: Settings = Depends(get_settings),
        kb: KnowledgeBase = Depends(get_kb),
    ) -> Response:
        if choose_format(http.headers.get("accept")) == SSE:
            return StreamingResponse(
                sse_stream(request, llm, open_gateway, settings, kb),
                media_type="text/event-stream",
                headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"},
            )
        # JSON-режим: если Go оборвал соединение (таймаут ожидания), цикл отменяется,
        # MCP-клиент закрывается. Отмена не откатывает уже сохранённое в Go (контракт §7).
        work = asyncio.create_task(process(request, llm, open_gateway, settings, kb))
        try:
            while True:
                done, _ = await asyncio.wait({work}, timeout=DISCONNECT_POLL_S)
                if done:
                    return JSONResponse(work.result().model_dump(mode="json"))
                if await http.is_disconnected():
                    log.info("Клиент оборвал соединение: цикл отменён")
                    return Response(status_code=499)
        finally:
            if not work.done():
                work.cancel()

    return app


app = create_app()
