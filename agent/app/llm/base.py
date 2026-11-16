from dataclasses import dataclass, field
from typing import Any, Protocol


@dataclass
class ToolCall:
    id: str
    name: str
    args: dict[str, Any] = field(default_factory=dict)


@dataclass
class LLMResponse:
    """Либо итоговый текст, либо запросы инструментов."""

    text: str | None = None
    tool_calls: list[ToolCall] = field(default_factory=list)


@dataclass
class Message:
    role: str  # system | user | assistant | tool
    content: str
    tool_call_id: str | None = None
    tool_calls: list[ToolCall] = field(default_factory=list)


@dataclass
class ToolSpec:
    name: str
    description: str
    input_schema: dict[str, Any]


class LLMError(Exception):
    """Любой сбой провайдера (сеть, 5xx, невалидный ответ)."""


class LLMClient(Protocol):
    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse: ...
