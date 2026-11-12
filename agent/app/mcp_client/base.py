from dataclasses import dataclass, field
from typing import Any, Protocol

from app.llm.base import ToolSpec


class McpConnectionError(Exception):
    """Не удалось подключиться к MCP-серверу backend (сеть, 401, таймаут)."""


@dataclass
class ToolResult:
    ok: bool
    data: dict[str, Any] = field(default_factory=dict)
    code: str | None = None  # policy_denied | invalid_args | unknown_tool | mcp_error | ...
    message: str = ""
    retryable: bool = False


class ToolGateway(Protocol):
    async def list_tools(self) -> list[ToolSpec]: ...

    async def call_tool(
        self, name: str, args: dict[str, Any], timeout_s: float | None = None
    ) -> ToolResult: ...
