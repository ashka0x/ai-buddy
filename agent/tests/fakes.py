from typing import Any

from app.llm.base import ToolSpec
from app.mcp_client.base import ToolResult

DEFAULT_TOOLS = [
    ToolSpec("prepare_action", "Подготовить действие", {"type": "object"}),
    ToolSpec("execute_action", "Исполнить действие", {"type": "object"}),
    ToolSpec("get_profile", "Профиль", {"type": "object"}),
]


class FakeToolGateway:
    """Gateway без сети: результаты задаются заранее по имени инструмента."""

    def __init__(self, results: dict[str, ToolResult] | None = None):
        self.results = results or {}
        self.calls: list[tuple[str, dict[str, Any]]] = []
        self.timeouts: list[float | None] = []

    async def list_tools(self) -> list[ToolSpec]:
        return DEFAULT_TOOLS

    async def call_tool(
        self, name: str, args: dict[str, Any], timeout_s: float | None = None
    ) -> ToolResult:
        self.calls.append((name, args))
        self.timeouts.append(timeout_s)
        return self.results.get(name, ToolResult(ok=True, data={}))


def card(action_id="act-1", status="needs_confirmation", kind="create_leave", **over) -> dict:
    """structuredContent.action в формате контракта 1.0.1."""
    base = {
        "id": action_id,
        "kind": kind,
        "tool": "execute_action",
        "args": {"date": "2026-12-01"},
        "status": status,
        "result": None,
    }
    return {**base, **over}


def ok_action(**kw) -> ToolResult:
    action = card(**kw)
    return ToolResult(ok=True, data={"action": action}, action=action)


def tool_error(code: str, message: str = "Ошибка", details=None, action=None) -> ToolResult:
    return ToolResult(ok=False, code=code, message=message, details=details or [], action=action)
