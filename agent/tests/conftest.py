import pytest

from tests.mock_mcp.server import MockBackend, free_port, start_in_thread

free_port_for_tests = free_port

TOKEN_A = "token-user-a"
TOKEN_B = "token-user-b"
SERVICE_TOKEN = "service-secret-for-tests"
AUTH = {"Authorization": f"Bearer {SERVICE_TOKEN}"}


@pytest.fixture(autouse=True)
def _isolate_from_dotenv(monkeypatch):
    """Локальный agent/.env (ключ, реальный провайдер) не должен влиять на тесты: никакой сети."""
    from app.config import Settings, get_settings

    monkeypatch.setitem(Settings.model_config, "env_file", None)
    get_settings.cache_clear()
    yield
    get_settings.cache_clear()


@pytest.fixture
def backend() -> MockBackend:
    return MockBackend(valid_tokens={TOKEN_A, TOKEN_B})


@pytest.fixture
def mcp_url(backend):
    url, stop = start_in_thread(backend)
    yield url
    stop()


@pytest.fixture
def make_client(mcp_url):
    """TestClient с подменёнными настройками; override'ы можно передать словарём."""
    from fastapi.testclient import TestClient

    from app.api.main import create_app
    from app.config import Settings, get_settings

    def _make(overrides: dict | None = None, **settings_kw) -> TestClient:
        app = create_app()
        settings = Settings(
            **{
                "backend_mcp_url": mcp_url,
                "mcp_timeout_s": 3.0,
                "agent_service_token": SERVICE_TOKEN,
                **settings_kw,
            }
        )
        app.dependency_overrides[get_settings] = lambda: settings
        for dep, impl in (overrides or {}).items():
            app.dependency_overrides[dep] = impl
        return TestClient(app, headers=AUTH, raise_server_exceptions=False)

    return _make


def chat_body(
    token: str = TOKEN_A, message: str = "Оформи отгул 2026-12-01", request_id: str = "r-1"
) -> dict:
    return {
        "request_id": request_id,
        "conversation_id": "c-1",
        "user": {"id": "u-1", "role": "intern", "team_id": "t-3"},
        "message": message,
        "execution_context": {"run_token": token},
    }
