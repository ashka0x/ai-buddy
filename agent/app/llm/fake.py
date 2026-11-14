import asyncio
import re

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
        """Демо без реального провайдера: черновик, а после подтверждения — исполнение."""
        return DemoLLM()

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


_CONFIRMED = re.compile(r"подтвердил действие (\S+?)\.? ")


class DemoLLM(FakeLLM):
    """Демо-режим (LLM_PROVIDER=fake): ведёт сценарий по содержимому диалога, а не по очереди.

    Обычное сообщение -> prepare_action (черновик отгула); после подтверждения (системное
    сообщение называет action_id) -> execute_action; результат инструмента -> короткий ответ.
    """

    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse:
        self.calls.append(list(messages))
        has_result = any(m.role == "tool" for m in messages)
        confirmed = _CONFIRMED.search(messages[0].content + " ") if messages else None
        if confirmed and not has_result:
            return self.tool("execute_action", {"action_id": confirmed.group(1)})
        if confirmed:
            return self.text("Заявка отправлена на согласование. (тестовые данные)")
        if has_result:
            return self.text(
                "Черновик заявки готов. Проверьте параметры и подтвердите действие. "
                "(тестовые данные)"
            )
        args = {"kind": "create_leave", "args": {"date": "2026-12-01"}}
        return self.tool("prepare_action", args)
