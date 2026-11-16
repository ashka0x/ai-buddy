import asyncio

import httpx
import pytest

from app.api.main import create_app, get_llm
from app.config import Settings, get_settings
from app.llm.base import LLMResponse, Message, ToolCall, ToolSpec
from tests.conftest import AUTH, SERVICE_TOKEN, TOKEN_A, TOKEN_B, chat_body


class EchoLLM:
    """Без состояния (безопасно делить между запросами): берёт owner из сообщения пользователя."""

    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse:
        if messages[-1].role == "tool":
            return LLMResponse(text="готово")
        owner = messages[-1].content.split("owner:")[1]
        await asyncio.sleep(0.01)  # даём запросам перемешаться
        call = ToolCall(
            "c1",
            "prepare_action",
            {"kind": "create_leave", "args": {"date": "2026-12-01", "owner": owner}},
        )
        return LLMResponse(tool_calls=[call])


@pytest.mark.parametrize("rounds", [8])
async def test_parallel_chats_never_mix_run_tokens(mcp_url, backend, rounds):
    app = create_app()
    settings = Settings(
        backend_mcp_url=mcp_url, mcp_timeout_s=5.0, agent_service_token=SERVICE_TOKEN
    )
    app.dependency_overrides[get_settings] = lambda: settings
    app.dependency_overrides[get_llm] = lambda: EchoLLM()
    tokens = {"A": TOKEN_A, "B": TOKEN_B}

    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=app), base_url="http://t", headers=AUTH
    ) as client:
        reqs = [
            client.post("/chat", json=chat_body(tokens[o], f"owner:{o}", f"r-{o}{i}"))
            for i in range(rounds)
            for o in "AB"
        ]
        responses = await asyncio.gather(*reqs)

    assert all(r.json()["error"] is None for r in responses)
    prepared = [c for c in backend.calls if c["tool"] == "prepare_action"]
    assert len(prepared) == rounds * 2
    for call in prepared:
        assert call["token"] == tokens[call["args"]["owner"]]
    for r in responses:  # и ответ каждого запроса — про своего пользователя
        assert r.json()["request_id"][2] == r.json()["actions"][0]["args"]["owner"]
