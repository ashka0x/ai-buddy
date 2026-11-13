import asyncio

import pytest

from app.config import Settings
from app.llm.base import LLMError
from app.llm.fake import FakeLLM
from app.mcp_client.base import ToolResult
from app.orchestrator.loop import run_agent
from app.schemas import ChatRequest
from tests.fakes import FakeToolGateway

PREPARED = ToolResult(
    ok=True,
    data={
        "action_id": "act-1",
        "status": "needs_confirmation",
        "kind": "create_leave",
        "args": {"date": "2026-12-01"},
    },
)


def make_request(**over) -> ChatRequest:
    base = {
        "request_id": "r-1",
        "conversation_id": "c-1",
        "user": {"id": "u-1", "role": "intern", "team_id": "t-3"},
        "message": "Оформи отгул",
        "execution_context": {"run_token": "SECRET-TOKEN"},
    }
    if over.get("confirmed_action_id") and "message" not in over:
        over["message"] = ""
    return ChatRequest.model_validate({**base, **over})


def settings(**over) -> Settings:
    return Settings(**{"llm_timeout_s": 1.0, "agent_budget_s": 5.0, **over})


async def test_plain_text_answer():
    resp = await run_agent(
        make_request(), FakeLLM([FakeLLM.text("Привет!")]), FakeToolGateway(), settings()
    )
    assert resp.reply == "Привет!" and resp.actions == [] and resp.error is None


async def test_prepare_action_builds_card_from_backend_result():
    llm = FakeLLM(
        [
            FakeLLM.tool("prepare_action", {"kind": "create_leave", "args": {}}),
            FakeLLM.text("Подтвердите"),
        ]
    )
    resp = await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": PREPARED}), settings()
    )
    assert resp.reply == "Подтвердите"
    assert [(a.id, a.tool, a.status) for a in resp.actions] == [
        ("act-1", "create_leave", "needs_confirmation")
    ]
    assert resp.actions[0].args == {"date": "2026-12-01"}


async def test_policy_denied_is_explained_not_failed():
    denied = ToolResult(ok=False, code="policy_denied", message="Нет прав")
    llm = FakeLLM([FakeLLM.tool("prepare_action"), FakeLLM.text("У вас нет прав")])
    resp = await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": denied}), settings()
    )
    assert resp.actions == []  # у Go нет action_id -> карточку не выдумываем
    assert resp.reply == "У вас нет прав" and resp.error is None
    assert "policy_denied" in llm.calls[1][-1].content  # модель увидела отказ


async def test_invalid_args_marks_action_failed():
    bad = ToolResult(ok=False, code="invalid_args", message="Нет даты")
    llm = FakeLLM([FakeLLM.tool("prepare_action"), FakeLLM.text("Укажите дату")])
    resp = await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": bad}), settings()
    )
    assert resp.actions == [] and resp.reply == "Укажите дату"


async def test_unknown_tool_not_sent_to_backend():
    gw = FakeToolGateway()
    llm = FakeLLM([FakeLLM.tool("hack_the_planet"), FakeLLM.text("Не могу")])
    resp = await run_agent(make_request(), llm, gw, settings())
    assert gw.calls == [] and resp.actions == []
    assert "unknown_tool" in llm.calls[1][-1].content


async def test_execute_and_generic_tool_mapping():
    done = ToolResult(
        ok=True, data={"action_id": "act-1", "status": "done", "result": {"request_id": "req-1"}}
    )
    profile = ToolResult(ok=True, data={"name": "Тест"})
    llm = FakeLLM(
        [
            FakeLLM.tool("execute_action", {"action_id": "act-1"}, "c1"),
            FakeLLM.tool("get_profile", {}, "c2"),
            FakeLLM.text("ok"),
        ]
    )
    resp = await run_agent(
        make_request(confirmed_action_id="act-1"),
        llm,
        FakeToolGateway({"execute_action": done, "get_profile": profile}),
        settings(),
    )
    assert resp.actions[0].status == "done" and resp.actions[0].result == {"request_id": "req-1"}
    assert len(resp.actions) == 1  # get_profile — не действие, карточки нет


@pytest.mark.parametrize("status", ["running", "unknown", "done"])
async def test_execute_status_passthrough(status):
    res = ToolResult(ok=True, data={"action_id": "act-1", "status": status})
    llm = FakeLLM([FakeLLM.tool("execute_action", {"action_id": "act-1"}), FakeLLM.text("ok")])
    resp = await run_agent(
        make_request(confirmed_action_id="act-1"),
        llm,
        FakeToolGateway({"execute_action": res}),
        settings(),
    )
    assert resp.actions[0].status == status
    # unknown от Go — тоже неизвестный исход: ответ модели не нужен, повторов нет
    assert (resp.error.code if resp.error else None) == (
        "tool_outcome_unknown" if status == "unknown" else None
    )


async def test_unexpected_backend_status_becomes_unknown():
    res = ToolResult(ok=True, data={"action_id": "act-1", "status": "weird"})
    llm = FakeLLM([FakeLLM.tool("execute_action", {"action_id": "act-1"}), FakeLLM.text("ok")])
    resp = await run_agent(
        make_request(confirmed_action_id="act-1"),
        llm,
        FakeToolGateway({"execute_action": res}),
        settings(),
    )
    assert resp.actions[0].status == "unknown"


async def test_execute_transport_failure_is_unknown_and_not_retried():
    lost = ToolResult(ok=False, code="mcp_error", message="timeout", retryable=True)
    gw = FakeToolGateway({"execute_action": lost})
    llm = FakeLLM(
        [
            FakeLLM.tool("execute_action", {"action_id": "act-1"}),
            FakeLLM.text("не должно вызваться"),
        ]
    )
    resp = await run_agent(make_request(confirmed_action_id="act-1"), llm, gw, settings())
    assert resp.error.code == "tool_outcome_unknown" and resp.error.retryable is False
    assert [(a.id, a.status) for a in resp.actions] == [("act-1", "unknown")]
    assert len(gw.calls) == 1 and len(llm.calls) == 1  # ни повторного execute, ни ответа модели


async def test_execute_denied_keeps_go_action_id():
    denied = ToolResult(ok=False, code="policy_denied", message="Нет прав")
    llm = FakeLLM([FakeLLM.tool("execute_action", {"action_id": "act-7"}), FakeLLM.text("Отказ")])
    resp = await run_agent(
        make_request(confirmed_action_id="act-7"),
        llm,
        FakeToolGateway({"execute_action": denied}),
        settings(),
    )
    assert [(a.id, a.status) for a in resp.actions] == [("act-7", "denied")]


async def test_execute_error_without_action_id_has_no_card():
    bad = ToolResult(ok=False, code="invalid_args", message="x")
    llm = FakeLLM([FakeLLM.tool("execute_action", {}), FakeLLM.text("Ошибка")])
    resp = await run_agent(
        make_request(confirmed_action_id="act-1"),
        llm,
        FakeToolGateway({"execute_action": bad}),
        settings(),
    )
    assert resp.actions == []


async def test_prepare_success_without_action_id_has_no_card():
    res = ToolResult(ok=True, data={"status": "needs_confirmation"})
    llm = FakeLLM([FakeLLM.tool("prepare_action", {"kind": "k"}), FakeLLM.text("ok")])
    resp = await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": res}), settings()
    )
    assert resp.actions == []


async def test_empty_model_reply_gets_fallback():
    resp = await run_agent(
        make_request(), FakeLLM([FakeLLM.text("")]), FakeToolGateway(), settings()
    )
    assert resp.reply and resp.error is None


async def test_llm_timeout():
    resp = await run_agent(
        make_request(), FakeLLM([5.0]), FakeToolGateway(), settings(llm_timeout_s=0.05)
    )
    assert resp.error.code == "llm_timeout" and resp.error.retryable


async def test_llm_unexpected_exception_not_retryable():
    resp = await run_agent(
        make_request(), FakeLLM([RuntimeError("x")]), FakeToolGateway(), settings()
    )
    assert resp.error.code == "llm_unavailable" and resp.error.retryable


async def test_llm_provider_error_retryable():
    resp = await run_agent(
        make_request(), FakeLLM([LLMError("503")]), FakeToolGateway(), settings()
    )
    assert resp.error.code == "llm_unavailable" and resp.error.retryable


async def test_iteration_limit_keeps_actions():
    llm = FakeLLM([FakeLLM.tool("get_profile", call_id=f"c{i}") for i in range(10)])
    resp = await run_agent(make_request(), llm, FakeToolGateway(), settings(agent_max_iterations=3))
    assert resp.error.code == "step_limit" and resp.error.retryable is False


@pytest.mark.parametrize("script", [[5.0], []])
async def test_budget_exceeded(script):
    resp = await run_agent(
        make_request(),
        FakeLLM(script),
        FakeToolGateway(),
        settings(agent_budget_s=0.05 if script else 0.0, llm_timeout_s=3.0),
    )
    assert resp.error.code == "run_timeout" and not resp.error.retryable


async def test_token_never_reaches_llm_and_context_is_passed():
    llm = FakeLLM([FakeLLM.text("ok")])
    await run_agent(make_request(confirmed_action_id="act-9"), llm, FakeToolGateway(), settings())
    sent = " ".join(m.content for m in llm.calls[0])
    assert "SECRET-TOKEN" not in sent
    assert "intern" in sent and "t-3" in sent and "act-9" in sent


async def test_list_tools_failure_is_controlled_error():
    class BrokenGateway(FakeToolGateway):
        async def list_tools(self):
            raise ConnectionError("down")

    resp = await run_agent(make_request(), FakeLLM(), BrokenGateway(), settings())
    assert resp.error.code == "tool_error" and not resp.error.retryable and resp.actions == []


@pytest.mark.parametrize("confirmed,arg", [(None, "act-1"), ("act-1", "act-2"), ("act-1", None)])
async def test_execute_only_for_confirmed_action(confirmed, arg):
    gw = FakeToolGateway()
    args = {"action_id": arg} if arg else {}
    llm = FakeLLM([FakeLLM.tool("execute_action", args), FakeLLM.text("Не могу")])
    resp = await run_agent(make_request(confirmed_action_id=confirmed), llm, gw, settings())
    assert gw.calls == [] and resp.actions == []
    assert "not_confirmed" in llm.calls[1][-1].content


async def test_continuation_sends_no_empty_user_turn():
    llm = FakeLLM([FakeLLM.text("ok")])
    await run_agent(make_request(confirmed_action_id="act-1"), llm, FakeToolGateway(), settings())
    assert [m.role for m in llm.calls[0]] == ["system"]


async def test_mcp_call_limit():
    gw = FakeToolGateway()
    llm = FakeLLM([FakeLLM.tool("get_profile", call_id=f"c{i}") for i in range(10)])
    resp = await run_agent(
        make_request(), llm, gw, settings(agent_max_iterations=10, agent_max_mcp_calls=2)
    )
    assert len(gw.calls) == 2 and resp.error.code == "step_limit"


async def test_mcp_timeout_is_capped_by_remaining_budget():
    gw = FakeToolGateway()
    llm = FakeLLM([FakeLLM.tool("get_profile"), FakeLLM.text("ok")])
    await run_agent(make_request(), llm, gw, settings(mcp_timeout_s=10.0, agent_budget_s=2.0))
    assert 0 < gw.timeouts[0] <= 2.0


async def test_budget_spent_before_mcp_call():
    class SlowLLM(FakeLLM):
        async def complete(self, messages, tools):
            await asyncio.sleep(0.1)
            return await super().complete(messages, tools)

    llm = SlowLLM([FakeLLM.tool("get_profile"), FakeLLM.text("ok")])
    resp = await run_agent(
        make_request(), llm, FakeToolGateway(), settings(agent_budget_s=0.05, llm_timeout_s=1.0)
    )
    assert resp.error.code == "run_timeout"


async def test_identity_keys_stripped_from_tool_args():
    """AG-ACC-8: user_id/team_id от модели до backend не доходят, в карточке их нет."""
    llm = FakeLLM(
        [
            FakeLLM.tool(
                "prepare_action",
                {
                    "kind": "time_off",
                    "user_id": "u-evil",
                    "args": {"date": "2026-12-01", "team_id": "t-9", "days": [{"owner_id": "x", "n": 1}]},
                },
            ),
            FakeLLM.text("Готово"),
        ]
    )
    gw = FakeToolGateway({"prepare_action": PREPARED})
    await run_agent(make_request(), llm, gw, settings())
    assert gw.calls == [
        ("prepare_action", {"kind": "time_off", "args": {"date": "2026-12-01", "days": [{"n": 1}]}})
    ]
