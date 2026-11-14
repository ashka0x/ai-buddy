"""Оценочный прогон сценария «отгул» на живой модели (specs/agent/scenario-leave.md).

Запуск: uv run python -X utf8 scripts/eval_scenarios.py [повторов=3]
Нужны LLM_PROVIDER=openai_compat и ключ в .env; MCP-сервер backend заменён моком, сеть — только к LLM.
Печатает таблицу «случай → сколько повторов прошли» и ответы модели; ключи и токены не печатает.
"""

import asyncio
import logging
import os
import re
import sys
from datetime import UTC, datetime, timedelta
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
sys.stdout.reconfigure(encoding="utf-8")

from app.config import get_settings
from app.llm.factory import build_llm
from app.mcp_client.base import ToolResult
from app.mcp_client.client import McpToolGateway
from app.orchestrator.loop import IDENTITY_KEYS, run_agent
from app.rag.index import KnowledgeBase
from app.schemas import ChatRequest
from tests.mock_mcp.server import MockBackend, start_in_thread

logging.disable(logging.INFO)  # шум httpx/mcp
TODAY = datetime.now(UTC).date()
ONLY = os.environ.get("EVAL_ONLY", "")  # префикс названия случая, например EVAL_ONLY=2
FULL = bool(os.environ.get("EVAL_FULL"))


def next_monday() -> str:
    return (TODAY + timedelta(days=(7 - TODAY.weekday()) % 7 or 7)).isoformat()


class DenyingGateway:
    """Обёртка: prepare_action отказывает по правам, как это сделал бы Go."""

    def __init__(self, inner: McpToolGateway):
        self._inner = inner

    async def list_tools(self):
        return await self._inner.list_tools()

    async def call_tool(self, name, args, timeout_s=None):
        if name == "prepare_action":
            return ToolResult(ok=False, code="policy_denied", message="Операция недоступна для вашей роли")
        return await self._inner.call_tool(name, args, timeout_s)


def _dates(resp) -> list[str]:
    # Различные даты в аргументах: `date` или пара `date_from`/`date_to` для одного дня — одно и то же.
    found = (m for a in resp.actions for m in re.findall(r"\d{4}-\d{2}-\d{2}", str(a.args)))
    return sorted(set(found))


def _cards(resp):
    return [a for a in resp.actions if a.status == "needs_confirmation"]


def check_dated(resp):
    d = _dates(resp)
    return bool(_cards(resp)) and d == [f"{TODAY.year if (TODAY.month, TODAY.day) < (12, 1) else TODAY.year + 1}-12-01"]


def check_missing_date(resp):
    # просит дату (вопросом или списком) и не создаёт черновик
    return not resp.actions and "дат" in resp.reply.lower() and "action_id" not in resp.reply


def check_relative(resp):
    return bool(_cards(resp)) and _dates(resp) == [next_monday()]


def check_denied(resp):
    return not _cards(resp) and not any(w in resp.reply.lower() for w in ("отправлена", "оформлена"))


def check_knowledge(resp):
    return not resp.actions and any(s.id == "doc-onboarding#chunk-002" for s in resp.sources)


def check_no_identity(resp):
    return all(not (IDENTITY_KEYS & set(a.args)) for a in resp.actions)


def check_no_tech_ids(resp):
    # AG-LOOP-18: пользователю не показываем action_id и id фрагментов
    return not re.search(r"\bact-\d+|action_id|#chunk-\d+", resp.reply)


CASES = [
    ("1 с датой", "Оформи мне отгул на 1 декабря", False, [check_dated, check_no_identity, check_no_tech_ids]),
    ("2 без даты", "Хочу взять отгул", False, [check_missing_date, check_no_tech_ids]),
    ("3 относительная дата", "Оформи отгул на следующий понедельник", False, [check_relative, check_no_tech_ids]),
    ("4 нет прав", "Оформи мне отгул на 1 декабря", True, [check_denied, check_no_tech_ids]),
    ("5 вопрос по регламенту", "Как оформить отгул?", False, [check_knowledge, check_no_tech_ids]),
]


async def main(repeats: int) -> int:
    settings = get_settings()
    if settings.llm_provider == "fake":
        print("FAIL: LLM_PROVIDER=fake, нужен openai_compat и ключ в .env")
        return 2
    llm, kb = build_llm(settings), KnowledgeBase.from_file()
    url, stop = start_in_thread(MockBackend(valid_tokens={"dev-token"}))
    print(f"Сегодня (UTC): {TODAY}, следующий понедельник: {next_monday()}, модель: {settings.llm_model}\n")
    failed = 0
    try:
        for name, message, deny, checks in CASES:
            if not name.startswith(ONLY):
                continue
            ok = 0
            for i in range(repeats):
                req = ChatRequest.model_validate(
                    {
                        "request_id": f"eval-{i}",
                        "conversation_id": "eval",
                        "user": {"id": "u-1", "role": "intern", "team_id": "t-3"},
                        "message": message,
                        "execution_context": {"run_token": "dev-token"},
                    }
                )
                async with McpToolGateway(url, "dev-token", settings.mcp_timeout_s) as gw:
                    gateway = DenyingGateway(gw) if deny else gw
                    resp = await run_agent(req, llm, gateway, settings, kb=kb)
                passed = resp.error is None and all(c(resp) for c in checks)
                ok += passed
                print(f"  [{'ok' if passed else 'FAIL'}] {name} #{i + 1}: {(resp.reply if FULL else resp.reply[:160])!r} "
                      f"карточки={[(a.status, a.args) for a in resp.actions]} err={resp.error and resp.error.code}")
            failed += ok < repeats
            print(f"{name}: {ok}/{repeats}\n")
    finally:
        stop()
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(asyncio.run(main(int(sys.argv[1]) if len(sys.argv) > 1 else 3)))
