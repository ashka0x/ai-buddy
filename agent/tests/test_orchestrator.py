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
        "tool": "create_leave",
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
            FakeLLM.tool("prepare_action", {"tool": "create_leave", "args": {}}),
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
    assert resp.actions[0].status == "denied" and resp.actions[0].result["code"] == "policy_denied"
    assert resp.reply == "У вас нет прав" and resp.error is None
    assert "policy_denied" in llm.calls[1][-1].content  # модель увидела отказ


async def test_invalid_args_marks_action_failed():
    bad = ToolResult(ok=False, code="invalid_args", message="Нет даты")
    llm = FakeLLM([FakeLLM.tool("prepare_action"), FakeLLM.text("Укажите дату")])
    resp = await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": bad}), settings()
    )
    assert resp.actions[0].status == "failed" and resp.reply == "Укажите дату"


async def test_unknown_tool_not_sent_to_backend():
    gw = FakeToolGateway()
    llm = FakeLLM([FakeLLM.tool("hack_the_planet"), FakeLLM.text("Не могу")])
    resp = await run_agent(make_request(), llm, gw, settings())
    assert gw.calls == [] and resp.actions[0].result["code"] == "unknown_tool"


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
    assert resp.actions[1].tool == "get_profile" and resp.actions[1].result == {"name": "Тест"}


async def test_llm_timeout():
    resp = await run_agent(
        make_request(), FakeLLM([5.0]), FakeToolGateway(), settings(llm_timeout_s=0.05)
    )
    assert resp.error.code == "llm_timeout" and resp.error.retryable


async def test_llm_unexpected_exception_not_retryable():
    resp = await run_agent(
        make_request(), FakeLLM([RuntimeError("x")]), FakeToolGateway(), settings()
    )
    assert resp.error.code == "llm_error" and not resp.error.retryable


async def test_llm_provider_error_retryable():
    resp = await run_agent(
        make_request(), FakeLLM([LLMError("503")]), FakeToolGateway(), settings()
    )
    assert resp.error.code == "llm_error" and resp.error.retryable


async def test_iteration_limit_keeps_actions():
    llm = FakeLLM([FakeLLM.tool("get_profile", call_id=f"c{i}") for i in range(10)])
    resp = await run_agent(make_request(), llm, FakeToolGateway(), settings(agent_max_iterations=3))
    assert resp.error.code == "iteration_limit" and len(resp.actions) == 3


@pytest.mark.parametrize("script", [[5.0], []])
async def test_budget_exceeded(script):
    resp = await run_agent(
        make_request(),
        FakeLLM(script),
        FakeToolGateway(),
        settings(agent_budget_s=0.05 if script else 0.0, llm_timeout_s=3.0),
    )
    assert resp.error.code == "budget_exceeded" and not resp.error.retryable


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
    assert resp.error.code == "mcp_error" and resp.error.retryable and resp.actions == []
