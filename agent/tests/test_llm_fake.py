import asyncio

import pytest

from app.config import Settings
from app.llm.base import LLMError, Message
from app.llm.factory import LLMNotConfigured, build_llm
from app.llm.fake import FakeLLM


async def test_returns_script_in_order_and_records_calls():
    llm = FakeLLM([FakeLLM.tool("prepare_action", {"a": 1}), FakeLLM.text("готово")])
    first = await llm.complete([Message("user", "hi")], [])
    second = await llm.complete([Message("user", "again")], [])
    assert first.tool_calls[0].name == "prepare_action"
    assert second.text == "готово"
    assert len(llm.calls) == 2 and llm.calls[0][0].content == "hi"


async def test_raises_scripted_exception():
    llm = FakeLLM([LLMError("boom")])
    with pytest.raises(LLMError):
        await llm.complete([], [])


async def test_delay_item_sleeps():
    llm = FakeLLM([0.05])
    resp = await asyncio.wait_for(llm.complete([], []), timeout=1)
    assert resp.text == ""


async def test_empty_script_fallback():
    resp = await FakeLLM().complete([], [])
    assert "сценарий закончился" in resp.text


def test_factory_fake_and_unknown():
    assert isinstance(build_llm(Settings(llm_provider="fake")), FakeLLM)
    with pytest.raises(LLMNotConfigured):
        build_llm(Settings(llm_provider="openai"))
