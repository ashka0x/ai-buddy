import asyncio

import pytest

from app.config import Settings
from app.llm.base import LLMError, Message
from app.llm.factory import LLMNotConfigured, build_llm
from app.llm.fake import FakeLLM


async def test_returns_script_in_order_and_records_calls():
    llm = FakeLLM([FakeLLM.tool("prepare_action", {"a": 1}), FakeLLM.text("готово")])
    first = await llm.complete([Message("user", "hi")], [])
    second = await llm.complete([Message("user", "again")], [])
    assert first.tool_calls[0].name == "prepare_action"
    assert second.text == "готово"
    assert len(llm.calls) == 2 and llm.calls[0][0].content == "hi"


async def test_raises_scripted_exception():
    llm = FakeLLM([LLMError("boom")])
    with pytest.raises(LLMError):
        await llm.complete([], [])


async def test_delay_item_sleeps():
    llm = FakeLLM([0.05])
    resp = await asyncio.wait_for(llm.complete([], []), timeout=1)
    assert resp.text == ""


async def test_empty_script_fallback():
    resp = await FakeLLM().complete([], [])
    assert "сценарий закончился" in resp.text


def test_factory_fake_and_unknown():
    assert isinstance(build_llm(Settings(llm_provider="fake")), FakeLLM)
    with pytest.raises(LLMNotConfigured):
        build_llm(Settings(llm_provider="openai"))


async def test_demo_llm_runs_prepare_then_execute_flow():
    from app.llm.base import Message

    demo = FakeLLM.demo()
    first = await demo.complete(
        [Message("system", "роль"), Message("user", "отгул 2026-12-01")], []
    )
    assert first.tool_calls[0].name == "prepare_action"
    tool_msg = Message("tool", '{"action":{"status":"needs_confirmation"}}', tool_call_id="c")
    done = await demo.complete(
        [Message("system", "роль"), Message("user", "отгул 2026-12-01"), tool_msg], []
    )
    assert "Черновик" in done.text

    sys_confirmed = "Пользователь подтвердил действие act-5. Исполни его"
    run = await demo.complete([Message("system", sys_confirmed)], [])
    assert run.tool_calls[0].name == "execute_action" and run.tool_calls[0].args == {
        "action_id": "act-5"
    }
    done_msg = Message("tool", '{"action":{"status":"done"}}', tool_call_id="c")
    final = await demo.complete([Message("system", sys_confirmed), done_msg], [])
    assert "отправлена" in final.text


async def test_demo_asks_for_date_and_does_not_claim_success_on_tool_error():
    demo = FakeLLM.demo()
    reply = await demo.complete([Message("user", "Хочу отгул")], [])
    assert not reply.tool_calls and "YYYY-MM-DD" in reply.text
    reply = await demo.complete(
        [
            Message("system", "Пользователь подтвердил действие act-5. Исполни его"),
            Message("tool", '{"error":{"code":"permission_denied","message":"Отказано"}}'),
        ],
        [],
    )
    assert "не выполнено" in reply.text and "отправлена" not in reply.text


async def test_demo_identity_and_knowledge():
    from app.llm.base import ToolSpec

    demo = FakeLLM.demo()
    reply = await demo.complete([Message("user", "Кто я?")], [])
    assert reply.tool_calls[0].name == "get_current_user"
    reply = await demo.complete([Message("tool", '{"id":"u-1","role":"intern"}')], [])
    assert "intern" in reply.text
    reply = await demo.complete(
        [Message("user", "как настроить avito-cli")],
        [
            ToolSpec(name="search_knowledge", description="", input_schema={}),
        ],
    )
    assert reply.tool_calls[0].name == "search_knowledge"
    reply = await demo.complete([Message("tool", '{"results":[{"text":"Инструкция"}]}')], [])
    assert "Инструкция" in reply.text


async def test_demo_knowledge_question_after_leave_does_not_prepare_again():
    from app.llm.base import ToolSpec

    reply = await FakeLLM.demo().complete(
        [
            Message("user", "Отгул на 2026-12-01"),
            Message("assistant", "Заявка отправлена"),
            Message("user", "Как настроить avito-cli?"),
        ],
        [ToolSpec(name="search_knowledge", description="", input_schema={})],
    )
    assert reply.tool_calls[0].name == "search_knowledge"


async def test_demo_accepts_date_answer_after_clarification():
    reply = await FakeLLM.demo().complete(
        [
            Message("user", "Хочу отгул"),
            Message("assistant", "На какую дату?"),
            Message("user", "2026-12-01"),
        ],
        [],
    )
    assert reply.tool_calls[0].args["args"]["date"] == "2026-12-01"
