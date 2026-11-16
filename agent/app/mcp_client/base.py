from dataclasses import dataclass, field
from typing import Any, Protocol

from app.llm.base import ToolSpec


class McpConnectionError(Exception):
    """Не удалось подключиться к MCP-серверу backend (сеть, 401, таймаут)."""


@dataclass
class ToolResult:
    ok: bool
    data: dict[str, Any] = field(default_factory=dict)
    code: str | None = (
        None  # permission_denied | invalid_arguments | outcome_unknown | unknown_tool | mcp_error | ...
    )
    message: str = ""
    retryable: bool = False
    action: dict[str, Any] | None = None  # structuredContent.action как есть (контракт 1.0.1)
    details: list[Any] = field(default_factory=list)  # error.details (field/code/message)


class ToolGateway(Protocol):
    async def list_tools(self) -> list[ToolSpec]: ...

    async def call_tool(
        self, name: str, args: dict[str, Any], timeout_s: float | None = None
    ) -> ToolResult: ...
