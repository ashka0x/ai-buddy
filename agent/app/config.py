from functools import lru_cache

from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    llm_provider: str = "fake"
    llm_model: str = ""
    llm_api_key: str = ""
    llm_timeout_s: float = 30.0

    agent_max_iterations: int = 5
    agent_budget_s: float = 90.0

    backend_mcp_url: str = "http://localhost:8080/mcp"
    mcp_timeout_s: float = 10.0


@lru_cache
def get_settings() -> Settings:
    return Settings()
