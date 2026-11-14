import pytest

from app.api.main import get_llm
from app.llm.fake import FakeLLM
from tests.conftest import TOKEN_A, chat_body


def test_health(make_client):
    assert make_client().get("/health").json() == {"status": "ok"}


def test_invalid_body_is_422_error_response(make_client):
    resp = make_client().post("/chat", json={"request_id": "r-9", "message": "x"})
    assert resp.status_code == 422
    body = resp.json()
    assert body["request_id"] == "r-9"
    assert body["error"]["code"] == "invalid_request" and body["error"]["retryable"] is False


def test_full_slice_prepare_action_through_mock_mcp(make_client, backend):
    resp = make_client().post("/chat", json=chat_body())
    body = resp.json()
    assert resp.status_code == 200 and body["error"] is None
    assert body["actions"][0]["status"] == "needs_confirmation"
    assert body["actions"][0]["id"] == "act-1" and body["actions"][0]["kind"] == "create_leave"
    assert body["actions"][0]["tool"] == "execute_action"
    assert "тестовые данные" in body["reply"]
    assert backend.calls[0]["token"] == TOKEN_A
    assert TOKEN_A not in resp.text


def test_policy_denied_flow(make_client):
    llm = lambda: FakeLLM(
        [
            FakeLLM.tool("prepare_action", {"kind": "forbidden_kind", "args": {}}),
            FakeLLM.text("Нет прав"),
        ]
    )
    body = make_client({get_llm: llm}).post("/chat", json=chat_body()).json()
    # Go не вернул action_id -> карточки нет, причину объясняет текст.
    assert body["actions"] == [] and body["reply"] == "Нет прав"


def test_invalid_args_flow(make_client):
    llm = lambda: FakeLLM(
        [
            FakeLLM.tool("prepare_action", {"kind": "create_leave", "args": {}}),
            FakeLLM.text("Нужна дата"),
        ]
    )
    body = make_client({get_llm: llm}).post("/chat", json=chat_body()).json()
    assert body["actions"] == [] and body["reply"] == "Нужна дата"


def test_confirmed_action_executes(make_client, backend):
    client = make_client()
    client.post("/chat", json=chat_body())  # создаёт act-1
    llm = lambda: FakeLLM(
        [FakeLLM.tool("execute_action", {"action_id": "act-1"}), FakeLLM.text("Заявка создана")]
    )
    client.app.dependency_overrides[get_llm] = llm
    body = client.post(
        "/chat", json={**chat_body(message=""), "confirmed_action_id": "act-1"}
    ).json()
    assert (
        body["actions"][0]["status"] == "done"
        and body["actions"][0]["result"]["request_id"] == "req-101"
    )


def test_bad_token_gives_controlled_tool_error(make_client):
    body = make_client().post("/chat", json=chat_body(token="wrong")).json()
    assert body["error"]["code"] == "tool_error" and not body["error"]["retryable"]


def test_unreachable_backend_gives_controlled_error(make_client):
    body = (
        make_client(backend_mcp_url="http://127.0.0.1:1/mcp", mcp_timeout_s=2)
        .post("/chat", json=chat_body())
        .json()
    )
    assert body["error"]["code"] == "tool_error"


def test_422_never_echoes_run_token(make_client):
    body = chat_body(token="SUPER-SECRET-RUN-TOKEN")
    body["version"] = "2"
    resp = make_client().post("/chat", json=body)
    assert resp.status_code == 422 and "SUPER-SECRET-RUN-TOKEN" not in resp.text


def test_invalid_json_is_400(make_client):
    resp = make_client().post(
        "/chat", content=b"{not json", headers={"Content-Type": "application/json"}
    )
    assert resp.status_code == 400
    assert resp.json() == {
        "request_id": None,
        "error": {"code": "invalid_json", "message": "Некорректный JSON.", "retryable": False},
    }


def test_empty_llm_reply_gets_fallback_text(make_client):
    llm = lambda: FakeLLM([FakeLLM.text("   ")])
    body = make_client({get_llm: llm}).post("/chat", json=chat_body()).json()
    assert body["reply"].strip() and body["error"] is None


def test_unhandled_error_is_500_without_details(make_client):
    def boom():
        raise RuntimeError("secret internals")

    resp = make_client({get_llm: boom}).post("/chat", json=chat_body())
    assert resp.status_code == 500
    assert resp.json()["error"]["code"] == "internal_error"
    assert "secret internals" not in resp.text


# --- служебная авторизация Go -> Agent ---


def test_chat_without_service_token_is_401(make_client):
    resp = make_client().post("/chat", json=chat_body(), headers={"Authorization": ""})
    assert resp.status_code == 401
    assert resp.headers["www-authenticate"] == "Bearer"
    assert resp.json()["error"]["code"] == "unauthorized"


def test_chat_with_wrong_service_token_is_401(make_client):
    resp = make_client().post("/chat", json=chat_body(), headers={"Authorization": "Bearer nope"})
    assert resp.status_code == 401


def test_run_token_is_not_accepted_as_service_token(make_client):
    resp = make_client().post(
        "/chat", json=chat_body(), headers={"Authorization": f"Bearer {TOKEN_A}"}
    )
    assert resp.status_code == 401


def test_auth_checked_before_validation(make_client):
    resp = make_client().post("/chat", json={}, headers={"Authorization": "Bearer nope"})
    assert resp.status_code == 401


def test_unconfigured_service_token_fails_closed(make_client):
    client = make_client(agent_service_token="")
    resp = client.post("/chat", json=chat_body())
    assert resp.status_code == 503
    assert resp.json()["error"] == {
        "code": "agent_unavailable",
        "message": "Агент не настроен.",
        "retryable": True,
    }


def test_oversized_body_is_413(make_client):
    resp = make_client().post("/chat", content=b"x" * ((1 << 20) + 1))
    assert resp.status_code == 413 and resp.json()["error"]["code"] == "payload_too_large"


def test_health_needs_no_auth(make_client):
    assert make_client().get("/health", headers={"Authorization": ""}).status_code == 200


class _HangingBackend:
    """Живой сервер агента с «зависшей» моделью и учётом открытия/закрытия MCP-клиента."""

    def __init__(self, monkeypatch):
        import threading
        import time

        import uvicorn

        from app.api import main as main_mod
        from app.api.main import create_app, get_gateway_factory
        from app.config import Settings, get_settings
        from tests.conftest import SERVICE_TOKEN, free_port_for_tests
        from tests.fakes import FakeToolGateway

        monkeypatch.setattr(main_mod, "DISCONNECT_POLL_S", 0.1)
        self.opened, self.closed = threading.Event(), threading.Event()
        owner = self

        class Gateway:
            async def __aenter__(self):
                owner.opened.set()
                return FakeToolGateway()

            async def __aexit__(self, *exc):
                owner.closed.set()

        app = create_app()
        settings = Settings(agent_service_token=SERVICE_TOKEN, llm_timeout_s=30.0)
        app.dependency_overrides[get_settings] = lambda: settings
        app.dependency_overrides[get_llm] = lambda: FakeLLM([20.0])  # модель «зависла»
        app.dependency_overrides[get_gateway_factory] = lambda: (lambda token: Gateway())

        self.port = free_port_for_tests()
        self.server = uvicorn.Server(uvicorn.Config(app, port=self.port, log_level="warning"))
        self.thread = threading.Thread(target=self.server.run, daemon=True)
        self.thread.start()
        while not self.server.started:
            time.sleep(0.02)

    def stop(self):
        self.server.should_exit = True
        self.thread.join(timeout=5)


@pytest.fixture
def hanging_backend(monkeypatch):
    be = _HangingBackend(monkeypatch)
    yield be
    be.stop()


def test_json_mode_cancels_loop_when_client_disconnects(hanging_backend):
    """Go оборвал соединение (таймаут ожидания) -> цикл отменён, MCP-клиент закрыт (контракт §7)."""
    import httpx2

    from tests.conftest import AUTH

    with pytest.raises(httpx2.TimeoutException):
        httpx2.post(
            f"http://127.0.0.1:{hanging_backend.port}/chat",
            json=chat_body(),
            headers=AUTH,
            timeout=0.5,
        )
    assert hanging_backend.opened.is_set()
    assert hanging_backend.closed.wait(3), "MCP-клиент не закрыт после обрыва соединения"


def test_sse_mode_cancels_loop_when_client_disconnects(hanging_backend):
    """То же для SSE: клиент закрыл поток после status -> цикл отменён, MCP-клиент закрыт."""
    import httpx2

    from tests.conftest import AUTH

    headers = {**AUTH, "Accept": "text/event-stream"}
    url = f"http://127.0.0.1:{hanging_backend.port}/chat"
    with httpx2.stream("POST", url, json=chat_body(), headers=headers, timeout=5) as resp:
        first = next(resp.iter_lines())  # event: status (accepted)
        assert first == "event: status"
        assert hanging_backend.opened.wait(3)
    # выход из with закрывает соединение, не дожидаясь final
    assert hanging_backend.closed.wait(3), "MCP-клиент не закрыт после обрыва SSE"
