import asyncio
import json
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
    """Детерминированный демонстрационный сценарий, без внешней модели."""

    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse:
        self.calls.append(list(messages))
        confirmed = _CONFIRMED.search(messages[0].content + " ") if messages else None
        tool_messages = [m for m in messages if m.role == "tool"]
        if tool_messages:
            try:
                data = json.loads(tool_messages[-1].content)
            except (ValueError, TypeError):
                return self.text(
                    "Не удалось прочитать результат инструмента. Проверьте статус заявки."
                )
            if data.get("error"):
                return self.text(
                    "Действие не выполнено: "
                    + str(data["error"].get("message", "ошибка инструмента"))
                )
            action = data.get("action") or {}
            if action.get("status") == "done":
                return self.text("Заявка отправлена на согласование. (тестовые данные)")
            if action.get("status") == "needs_confirmation":
                return self.text(
                    "Черновик заявки готов. Проверьте дату и нажмите кнопку подтверждения. "
                    "(тестовые данные)"
                )
            if action:
                return self.text("Текущее состояние заявки: " + str(action.get("status")))
            if "id" in data and "role" in data:
                latest_user = next((m.content for m in reversed(messages) if m.role == "user"), "")
                if re.search(r"get_current_user|user\.id|идентификатор", latest_user):
                    return self.text(f"Ваш идентификатор: {data['id']}. (тестовые данные)")
                return self.text(
                    f"Ваша роль: {data['role']}, команда: {data.get('team_id') or 'не указана'}. "
                    "(тестовые данные)"
                )
            hits = data.get("results", [])
            if hits:
                return self.text(
                    "\n\n".join(str(hit.get("text", "")) for hit in hits)
                    + "\n(Тестовые материалы, не регламент Авито.)"
                )
            return self.text("В тестовой базе знаний подходящих материалов не найдено.")
        if confirmed:
            return self.tool("execute_action", {"action_id": confirmed.group(1)})
        user_texts = [m.content for m in messages if m.role == "user"]
        text = user_texts[-1] if user_texts else ""
        if re.search(
            r"кто я|мо[яй] (?:роль|команда)|who am i|current user|get_current_user",
            text,
            re.IGNORECASE,
        ):
            return self.tool("get_current_user")
        context = " ".join(user_texts)
        asks_leave = re.search(r"отгул|leave", text, re.IGNORECASE)
        supplies_date = re.fullmatch(r"\s*(?:на\s+)?\d{4}-\d{2}-\d{2}\.?\s*", text)
        if asks_leave or (supplies_date and re.search(r"отгул|leave", context, re.IGNORECASE)):
            dates = re.findall(r"(?<!\d)\d{4}-\d{2}-\d{2}(?!\d)", context)
            if not dates:
                return self.text(
                    "На какую дату оформить отгул? Укажите один день в формате YYYY-MM-DD."
                )
            return self.tool(
                "prepare_action", {"kind": "create_leave", "args": {"date": dates[-1]}}
            )
        if any(t.name == "search_knowledge" for t in tools):
            return self.tool("search_knowledge", {"query": text})
        return self.text(
            "Могу помочь найти инструкцию или подготовить заявку на отгул с конкретной датой."
        )
