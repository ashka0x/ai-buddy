import hmac
import logging
from collections.abc import Awaitable, Callable
from contextlib import AbstractAsyncContextManager

from fastapi import Depends, FastAPI, Request, Response
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse

from app.config import Settings, get_settings
from app.llm.base import LLMClient
from app.llm.factory import build_llm
from app.logging import setup_logging
from app.mcp_client.base import McpConnectionError, ToolGateway
from app.mcp_client.client import McpToolGateway
from app.orchestrator.loop import USER_MESSAGES, run_agent
from app.schemas import AgentError, ChatRequest, ChatResponse, ErrorResponse

log = logging.getLogger(__name__)

MAX_BODY_BYTES = 1 << 20  # 1 MiB, agent-api.yaml#PayloadTooLarge

GatewayFactory = Callable[[str], AbstractAsyncContextManager[ToolGateway]]


def get_llm(settings: Settings = Depends(get_settings)) -> LLMClient:
    return build_llm(settings)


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


def create_app() -> FastAPI:
    setup_logging()
    app = FastAPI(title="AI-buddy agent")

    @app.middleware("http")
    async def service_auth(
        request: Request, call_next: Callable[[Request], Awaitable[Response]]
    ) -> Response:
        # Служебная авторизация Go -> Agent. Раньше разбора тела: без секрета ни 422, ни 413.
        if request.url.path == "/chat":
            expected = request.app.dependency_overrides.get(get_settings, get_settings)()
            secret = expected.agent_service_token.get_secret_value()
            if not secret:
                log.error("AGENT_SERVICE_TOKEN не задан: /chat закрыт")
                return error_response(
                    503, "agent_unavailable", "Агент не настроен.", retryable=True
                )
            if not _bearer_ok(request.headers.get("authorization", ""), secret):
                return error_response(401, "unauthorized", "Нет или неверна служебная авторизация.")
            length = request.headers.get("content-length", "")
            if length.isdigit() and int(length) > MAX_BODY_BYTES:
                return error_response(413, "payload_too_large", "Тело запроса больше 1 MiB.")
        return await call_next(request)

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

    @app.exception_handler(Exception)
    async def internal_error(_: Request, exc: Exception) -> JSONResponse:
        log.error("Unhandled error: %s", type(exc).__name__)
        return error_response(500, "internal_error", "Внутренняя ошибка агента.")

    @app.get("/health")
    async def health() -> dict[str, str]:
        return {"status": "ok"}

    @app.post("/chat", response_model=ChatResponse)
    async def chat(
        request: ChatRequest,
        llm: LLMClient = Depends(get_llm),
        open_gateway: GatewayFactory = Depends(get_gateway_factory),
        settings: Settings = Depends(get_settings),
    ) -> ChatResponse:
        token = request.execution_context.run_token.get_secret_value()
        try:
            async with open_gateway(token) as gateway:
                return await run_agent(request, llm, gateway, settings)
        except McpConnectionError:
            message = USER_MESSAGES["tool_error"]
            return ChatResponse(
                request_id=request.request_id,
                reply=message,
                error=AgentError(code="tool_error", retryable=False, message=message),
            )

    return app


app = create_app()
