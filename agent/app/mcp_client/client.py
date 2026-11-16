import asyncio
import logging
from contextlib import AsyncExitStack
from typing import Any

import httpx2
from mcp import Client, ClientSession
from mcp.client.streamable_http import streamable_http_client

from app.llm.base import ToolSpec
from app.mcp_client.base import McpConnectionError, ToolResult
from app.mcp_client.errors import parse_tool_result

logger = logging.getLogger(__name__)


class McpToolGateway:
    """MCP-клиент на одну обработку сообщения: свой run_token, никакого общего состояния."""

    def __init__(self, url: str, run_token: str, timeout_s: float = 10.0):
        self._url = url
        self._run_token = run_token
        self._timeout = timeout_s
        self._stack = AsyncExitStack()
        self._session: ClientSession | None = None

    async def __aenter__(self) -> "McpToolGateway":
        task = asyncio.current_task()
        before = task.cancelling() if task else 0
        try:
            async with asyncio.timeout(self._timeout):
                await self._connect()
        except (Exception, asyncio.CancelledError) as exc:
            # Отказ в соединении внутри anyio-группы задач приходит как CancelledError.
            # Закрытие стека выходит из cancel scope и снимает его отмену; если после этого
            # отмена всё ещё висит на задаче, её запросили снаружи — пробрасываем дальше.
            try:
                await self._stack.aclose()
            except (Exception, asyncio.CancelledError) as close_exc:
                logger.debug("MCP: ошибка при закрытии: %s", type(close_exc).__name__)
            if task and task.cancelling() > before:
                raise
            raise McpConnectionError(f"MCP недоступен: {type(exc).__name__}") from None
        return self

    async def _connect(self) -> None:
        http = await self._stack.enter_async_context(
            httpx2.AsyncClient(headers={"Authorization": f"Bearer {self._run_token}"})
        )
        # Client выполняет server/discover (ревизия MCP 2026-07-28); ClientSession.initialize()
        # использует legacy handshake, и Go-сервер его отвергает.
        client = await self._stack.enter_async_context(
            Client(
                streamable_http_client(self._url, http_client=http),
                read_timeout_seconds=self._timeout,
                cache=None,
            )
        )
        self._session = client.session

    async def __aexit__(self, *exc_info: object) -> None:
        await self._stack.aclose()

    async def list_tools(self) -> list[ToolSpec]:
        assert self._session is not None
        result = await asyncio.wait_for(self._session.list_tools(), self._timeout)
        return [
            ToolSpec(name=t.name, description=t.description or "", input_schema=t.input_schema)
            for t in result.tools
        ]

    async def call_tool(
        self, name: str, args: dict[str, Any], timeout_s: float | None = None
    ) -> ToolResult:
        assert self._session is not None
        try:
            res = await asyncio.wait_for(
                self._session.call_tool(name, args), timeout_s or self._timeout
            )
        except Exception as exc:
            return ToolResult(
                ok=False,
                code="mcp_error",
                message=f"Сбой вызова инструмента: {type(exc).__name__}",
                retryable=True,
            )
        text = "".join(getattr(c, "text", "") for c in res.content)
        # Структурированный ответ надёжнее текста: Go дублирует в text тот же JSON.
        return parse_tool_result(res.is_error, text, res.structured_content)
