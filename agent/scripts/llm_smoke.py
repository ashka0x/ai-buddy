"""Живая проверка LLM-провайдера из .env: простой ответ и вызов инструмента (tool calling).

Запуск: uv run python scripts/llm_smoke.py   (нужны LLM_PROVIDER=openai_compat и ключ в .env)
Печатает только результат проверки, не ключи и не тело ответа при ошибке.
"""

import asyncio
import sys

from app.config import get_settings
from app.llm.base import LLMError, Message, ToolSpec
from app.llm.factory import LLMNotConfigured, build_llm

TOOL = ToolSpec(
    name="get_weather",
    description="Возвращает погоду в городе",
    input_schema={
        "type": "object",
        "properties": {"city": {"type": "string"}},
        "required": ["city"],
    },
)


async def main() -> int:
    settings = get_settings()
    if settings.llm_provider == "fake":
        print("FAIL: LLM_PROVIDER=fake, это заглушка. Задайте openai_compat и ключ в .env")
        return 2
    try:
        llm = build_llm(settings)
    except LLMNotConfigured as exc:
        print(f"FAIL: провайдер не настроен ({exc})")
        return 2
    try:
        plain = await llm.complete([Message("user", "Ответь одним словом: привет")], [])
        print(f"текст: {'OK' if plain.text else 'FAIL (пусто)'}")
        call = await llm.complete([Message("user", "Какая погода в Москве? Используй инструмент.")], [TOOL])
    except LLMError as exc:
        print(f"FAIL: ошибка провайдера ({exc})")
        return 1
    ok = bool(call.tool_calls) and call.tool_calls[0].name == "get_weather"
    print(f"tool calling: {'OK' if ok else 'FAIL (модель не вызвала инструмент)'}")
    return 0 if plain.text and ok else 1


if __name__ == "__main__":
    sys.exit(asyncio.run(main()))
