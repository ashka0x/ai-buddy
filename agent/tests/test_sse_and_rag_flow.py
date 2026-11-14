import json

from app.api.main import get_llm
from app.llm.fake import FakeLLM
from app.orchestrator.loop import run_agent
from app.rag.index import KnowledgeBase
from tests.conftest import TOKEN_A, chat_body
from tests.fakes import FakeToolGateway
from tests.test_orchestrator import PREPARED, make_request, settings

SSE_HEADERS = {"Accept": "text/event-stream"}


def _sse_events(text: str) -> list[tuple[str, dict]]:
    out = []
    for frame in text.strip().split("\n\n"):
        if frame.startswith(":"):
            continue
        event, data = frame.split("\n", 1)
        out.append((event.removeprefix("event: "), json.loads(data.removeprefix("data: "))))
    return out


# --- SSE / Accept ---


def test_sse_status_action_final(make_client):
    resp = make_client().post("/chat", json=chat_body(), headers=SSE_HEADERS)
    assert resp.headers["content-type"].startswith("text/event-stream")
    assert resp.headers["cache-control"] == "no-cache"
    events = _sse_events(resp.text)
    names = [e for e, _ in events]
    assert names[0] == "status" and events[0][1]["stage"] == "accepted"
    assert names[-1] == "final" and names.count("final") == 1
    assert "action" in names
    final = events[-1][1]
    assert final["request_id"] == "r-1" and final["error"] is None
    assert final["actions"][0]["status"] == "needs_confirmation"
    assert TOKEN_A not in resp.text


def test_sse_controlled_failure_is_final_with_error(make_client):
    resp = make_client().post("/chat", json=chat_body(token="wrong"), headers=SSE_HEADERS)
    events = _sse_events(resp.text)
    assert events[-1][0] == "final" and events[-1][1]["error"]["code"] == "tool_error"


def test_sse_unexpected_failure_is_error_event(make_client, monkeypatch):
    import app.api.main as main_mod

    async def boom(*a, **kw):
        raise RuntimeError("secret internals")

    monkeypatch.setattr(main_mod, "run_agent", boom)
    resp = make_client().post("/chat", json=chat_body(), headers=SSE_HEADERS)
    events = _sse_events(resp.text)
    assert events[-1][0] == "error" and events[-1][1]["request_id"] == "r-1"
    assert "secret internals" not in resp.text


def test_sse_heartbeat_ping(make_client):
    def llm():
        return FakeLLM([0.3, FakeLLM.text("late")])

    client = make_client({get_llm: llm}, sse_heartbeat_s=0.05, llm_timeout_s=5)
    resp = client.post("/chat", json=chat_body(), headers=SSE_HEADERS)
    assert "\n: ping\n\n" in resp.text


def test_json_when_both_accepted_equally(make_client):
    resp = make_client().post(
        "/chat", json=chat_body(), headers={"Accept": "text/event-stream, application/json"}
    )
    assert resp.headers["content-type"].startswith("application/json")


def test_not_acceptable_is_406_json(make_client):
    resp = make_client().post("/chat", json=chat_body(), headers={"Accept": "text/html"})
    assert resp.status_code == 406 and resp.json()["error"]["code"] == "not_acceptable"


def test_unconfigured_llm_provider_is_503(make_client):
    resp = make_client(llm_provider="openai").post("/chat", json=chat_body())
    assert resp.status_code == 503 and resp.json()["error"]["code"] == "agent_unavailable"
    assert resp.json()["error"]["retryable"] is True


# --- поиск по базе знаний в цикле ---


async def test_search_knowledge_returns_only_allowed_and_fills_sources():
    llm = FakeLLM(
        [FakeLLM.tool("search_knowledge", {"query": "оформить отгул"}), FakeLLM.text("Вот так")]
    )
    gw = FakeToolGateway()
    resp = await run_agent(make_request(), llm, gw, settings(), kb=KnowledgeBase.from_file())
    assert gw.calls == []  # поиск локальный, MCP не трогаем
    assert resp.sources[0].id.startswith("doc-onboarding#")
    assert all(s.is_test_data for s in resp.sources)
    assert "doc-onboarding" in llm.calls[1][-1].content


async def test_search_knowledge_not_offered_without_kb():
    llm = FakeLLM([FakeLLM.tool("search_knowledge", {"query": "x"}), FakeLLM.text("ok")])
    resp = await run_agent(make_request(), llm, FakeToolGateway(), settings())
    assert resp.sources == []
    assert "unknown_tool" in llm.calls[1][-1].content


async def test_search_knowledge_bad_query_and_sources_kept_on_failure():
    llm = FakeLLM(
        [
            FakeLLM.tool("search_knowledge", {}, "c1"),
            FakeLLM.tool("search_knowledge", {"query": "отгул"}, "c2"),
            RuntimeError("boom"),
        ]
    )
    resp = await run_agent(
        make_request(), llm, FakeToolGateway(), settings(), kb=KnowledgeBase.from_file()
    )
    assert "invalid_args" in llm.calls[1][-1].content
    assert resp.error.code == "llm_unavailable" and resp.sources  # известные источники не теряем


async def test_emit_receives_stages_and_actions():
    events = []

    async def emit(name, data):
        events.append((name, data.get("stage") or data["action"]["id"]))

    llm = FakeLLM([FakeLLM.tool("prepare_action", {"kind": "k"}), FakeLLM.text("ok")])
    await run_agent(
        make_request(), llm, FakeToolGateway({"prepare_action": PREPARED}), settings(), emit=emit
    )
    assert events == [
        ("status", "thinking"),
        ("status", "calling_tool"),
        ("action", "act-1"),
        ("status", "thinking"),
    ]


async def test_search_stage_is_reported():
    stages = []

    async def emit(name, data):
        stages.append(data.get("stage"))

    llm = FakeLLM([FakeLLM.tool("search_knowledge", {"query": "отгул"}), FakeLLM.text("ok")])
    await run_agent(
        make_request(), llm, FakeToolGateway(), settings(), kb=KnowledgeBase.from_file(), emit=emit
    )
    assert "retrieving" in stages
