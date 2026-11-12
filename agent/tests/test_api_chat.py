from app.api.main import get_llm
from app.llm.fake import FakeLLM
from tests.conftest import TOKEN_A, chat_body


def test_health(make_client):
    assert make_client().get("/health").json() == {"status": "ok"}


def test_invalid_body_is_422(make_client):
    assert make_client().post("/chat", json={"message": "x"}).status_code == 422


def test_full_slice_prepare_action_through_mock_mcp(make_client, backend):
    resp = make_client().post("/chat", json=chat_body())
    body = resp.json()
    assert resp.status_code == 200 and body["error"] is None
    assert body["actions"][0]["status"] == "needs_confirmation"
    assert body["actions"][0]["id"] == "act-1" and body["actions"][0]["tool"] == "create_leave"
    assert "тестовые данные" in body["reply"]
    assert backend.calls[0]["token"] == TOKEN_A
    assert TOKEN_A not in resp.text


def test_policy_denied_flow(make_client):
    llm = lambda: FakeLLM(
        [
            FakeLLM.tool("prepare_action", {"tool": "forbidden_tool", "args": {}}),
            FakeLLM.text("Нет прав"),
        ]
    )
    body = make_client({get_llm: llm}).post("/chat", json=chat_body()).json()
    assert body["actions"][0]["status"] == "denied" and body["reply"] == "Нет прав"


def test_invalid_args_flow(make_client):
    llm = lambda: FakeLLM(
        [
            FakeLLM.tool("prepare_action", {"tool": "create_leave", "args": {}}),
            FakeLLM.text("Нужна дата"),
        ]
    )
    body = make_client({get_llm: llm}).post("/chat", json=chat_body()).json()
    assert body["actions"][0]["status"] == "failed" and body["reply"] == "Нужна дата"


def test_confirmed_action_executes(make_client, backend):
    client = make_client()
    client.post("/chat", json=chat_body())  # создаёт act-1
    llm = lambda: FakeLLM(
        [FakeLLM.tool("execute_action", {"action_id": "act-1"}), FakeLLM.text("Заявка создана")]
    )
    client.app.dependency_overrides[get_llm] = llm
    body = client.post("/chat", json={**chat_body(), "confirmed_action_id": "act-1"}).json()
    assert (
        body["actions"][0]["status"] == "done"
        and body["actions"][0]["result"]["request_id"] == "req-101"
    )


def test_bad_token_gives_controlled_mcp_error(make_client):
    body = make_client().post("/chat", json=chat_body(token="wrong")).json()
    assert body["error"]["code"] == "mcp_error" and body["error"]["retryable"]


def test_unreachable_backend_gives_controlled_error(make_client):
    body = (
        make_client(backend_mcp_url="http://127.0.0.1:1/mcp", mcp_timeout_s=2)
        .post("/chat", json=chat_body())
        .json()
    )
    assert body["error"]["code"] == "mcp_error"
