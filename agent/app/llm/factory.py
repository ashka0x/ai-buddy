from app.config import Settings
from app.llm.base import LLMClient
from app.llm.fake import FakeLLM
from app.llm.openai_compat import OpenAICompatLLM


class LLMNotConfigured(Exception):
    """Провайдер не выбран или не реализован: агент не может принять обращение."""


def build_llm(settings: Settings) -> LLMClient:
    if settings.llm_provider == "fake":
        return FakeLLM.demo()
    if settings.llm_provider == "openai_compat":
        if not (settings.llm_base_url and settings.llm_model):
            raise LLMNotConfigured("openai_compat: LLM_BASE_URL и LLM_MODEL обязательны")
        return OpenAICompatLLM(
            base_url=settings.llm_base_url,
            model=settings.llm_model,
            api_key=settings.llm_api_key.get_secret_value(),
            timeout_s=settings.llm_timeout_s,
        )
    raise LLMNotConfigured(settings.llm_provider)
