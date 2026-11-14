import ssl

import httpx
import truststore

from app.config import Settings
from app.llm.base import LLMClient
from app.llm.fake import FakeLLM
from app.llm.openai_compat import OpenAICompatLLM


class LLMNotConfigured(Exception):
    """Провайдер не выбран или не реализован: агент не может принять обращение."""


def _model_uri(settings: Settings) -> str:
    """Yandex AI Studio принимает модель как gpt://<folder_id>/<model>; готовый URI не трогаем."""
    model = settings.llm_model
    if settings.llm_folder_id and "://" not in model:
        return f"gpt://{settings.llm_folder_id}/{model}"
    return model


def build_llm(settings: Settings) -> LLMClient:
    if settings.llm_provider == "fake":
        return FakeLLM.demo()
    if settings.llm_provider == "openai_compat":
        if not (settings.llm_base_url and settings.llm_model):
            raise LLMNotConfigured("openai_compat: LLM_BASE_URL и LLM_MODEL обязательны")
        client = None
        if settings.llm_system_certs:
            ctx = truststore.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
            client = httpx.AsyncClient(timeout=settings.llm_timeout_s, verify=ctx)
        return OpenAICompatLLM(
            client=client,
            base_url=settings.llm_base_url,
            model=_model_uri(settings),
            project=settings.llm_folder_id,
            api_key=settings.llm_api_key.get_secret_value(),
            timeout_s=settings.llm_timeout_s,
        )
    raise LLMNotConfigured(settings.llm_provider)
