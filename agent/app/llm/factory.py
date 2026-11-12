from app.config import Settings
from app.llm.base import LLMClient
from app.llm.fake import FakeLLM


class LLMNotConfigured(Exception):
    """Провайдер не выбран или не реализован: агент не может принять обращение."""


def build_llm(settings: Settings) -> LLMClient:
    if settings.llm_provider == "fake":
        return FakeLLM.demo()
    raise LLMNotConfigured(settings.llm_provider)
