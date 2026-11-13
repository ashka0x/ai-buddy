from functools import lru_cache

from pydantic import SecretStr
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    # Общий секрет Go -> Agent. Пусто = /chat закрыт (fail-closed).
    agent_service_token: SecretStr = SecretStr("")

    llm_provider: str = "fake"
    llm_base_url: str = ""
    llm_model: str = ""
    llm_api_key: SecretStr = SecretStr("")
    # Yandex AI Studio: ID каталога; задаёт заголовок OpenAI-Project и URI модели gpt://<folder>/<model>
    llm_folder_id: str = ""
    llm_timeout_s: float = 30.0
    # Корпоративный TLS-прокси: брать доверенные CA из системного хранилища (Windows/macOS)
    llm_system_certs: bool = False

    agent_max_iterations: int = 5
    agent_budget_s: float = 120.0
    agent_max_mcp_calls: int = 8
    sse_heartbeat_s: float = 15.0

    backend_mcp_url: str = "http://localhost:8080/mcp"
    mcp_timeout_s: float = 10.0


@lru_cache
def get_settings() -> Settings:
    return Settings()
