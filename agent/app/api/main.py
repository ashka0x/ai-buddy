from collections.abc import Callable
from contextlib import AbstractAsyncContextManager

from fastapi import Depends, FastAPI

from app.config import Settings, get_settings
from app.llm.base import LLMClient
from app.llm.factory import build_llm
from app.logging import setup_logging
from app.mcp_client.base import McpConnectionError, ToolGateway
from app.mcp_client.client import McpToolGateway
from app.orchestrator.loop import USER_MESSAGES, run_agent
from app.schemas import AgentError, ChatRequest, ChatResponse

GatewayFactory = Callable[[str], AbstractAsyncContextManager[ToolGateway]]


def get_llm(settings: Settings = Depends(get_settings)) -> LLMClient:
    return build_llm(settings)


def get_gateway_factory(settings: Settings = Depends(get_settings)) -> GatewayFactory:
    def open_gateway(run_token: str) -> McpToolGateway:
        # Новый клиент на каждое сообщение: токен не живёт в общем состоянии.
        return McpToolGateway(settings.backend_mcp_url, run_token, settings.mcp_timeout_s)

    return open_gateway


def create_app() -> FastAPI:
    setup_logging()
    app = FastAPI(title="AI-buddy agent")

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
            message = USER_MESSAGES["mcp_error"]
            return ChatResponse(
                request_id=request.request_id,
                reply=message,
                error=AgentError(code="mcp_error", retryable=True, message=message),
            )

    return app


app = create_app()
