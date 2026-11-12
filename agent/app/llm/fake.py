import asyncio

from app.llm.base import LLMResponse, Message, ToolCall, ToolSpec


class FakeLLM:
    """Детерминированная LLM для тестов: отдаёт заготовленные ответы по очереди.

    Элемент очереди — LLMResponse, исключение (будет выброшено) или
    число секунд (имитация зависания: спим и затем отдаём пустой текст).
    """

    def __init__(self, script: list[LLMResponse | Exception | float] | None = None):
        self._script = list(script or [])
        self.calls: list[list[Message]] = []

    @classmethod
    def demo(cls) -> "FakeLLM":
        """Сценарий для локального запуска без реального провайдера."""
        return cls(
            [
                cls.tool(
                    "prepare_action", {"kind": "create_leave", "args": {"date": "2026-12-01"}}
                ),
                cls.text(
                    "Черновик заявки готов. Проверьте параметры и подтвердите действие. (тестовые данные)"
                ),
            ]
        )

    @staticmethod
    def text(value: str) -> LLMResponse:
        return LLMResponse(text=value)

    @staticmethod
    def tool(name: str, args: dict | None = None, call_id: str = "call-1") -> LLMResponse:
        return LLMResponse(tool_calls=[ToolCall(id=call_id, name=name, args=args or {})])

    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse:
        self.calls.append(list(messages))
        if not self._script:
            return LLMResponse(text="(FakeLLM: сценарий закончился)")
        item = self._script.pop(0)
        if isinstance(item, Exception):
            raise item
        if isinstance(item, (int, float)):
            await asyncio.sleep(item)
            return LLMResponse(text="")
        return item
