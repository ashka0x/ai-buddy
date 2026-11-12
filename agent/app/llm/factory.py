from app.config import Settings
from app.llm.base import LLMClient
from app.llm.fake import FakeLLM


def build_llm(settings: Settings) -> LLMClient:
    if settings.llm_provider == "fake":
        return FakeLLM.demo()
    raise NotImplementedError(
        f"LLM-провайдер {settings.llm_provider!r} не реализован (провайдер ещё не выбран)"
    )
