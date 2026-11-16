import json

import httpx
import pytest

from app.config import Settings
from app.llm.base import LLMError, Message, ToolCall, ToolSpec
from app.llm.factory import LLMNotConfigured, build_llm
from app.llm.openai_compat import OpenAICompatLLM

TOOLS = [ToolSpec("prepare_action", "d", {"type": "object"})]


def make(handler, api_key="k"):
    client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    return OpenAICompatLLM(
        base_url="http://x/v1/", model="m", api_key=api_key, timeout_s=5, client=client
    )


async def test_text_reply_and_request_shape():
    seen = {}

    def handler(req: httpx.Request) -> httpx.Response:
        seen["url"] = str(req.url)
        seen["auth"] = req.headers.get("authorization")
        seen["body"] = json.loads(req.content)
        return httpx.Response(200, json={"choices": [{"message": {"content": "привет"}}]})

    msgs = [
        Message("system", "s"),
        Message("assistant", "", tool_calls=[ToolCall("1", "prepare_action", {"a": 1})]),
        Message("tool", "ok", tool_call_id="1"),
    ]
    resp = await make(handler).complete(msgs, TOOLS)
    assert resp.text == "привет" and not resp.tool_calls
    assert seen["url"] == "http://x/v1/chat/completions"
    assert seen["auth"] == "Bearer k"
    assert seen["body"]["tools"][0]["function"]["name"] == "prepare_action"
    assert seen["body"]["messages"][1]["tool_calls"][0]["function"]["arguments"] == '{"a": 1}'
    assert seen["body"]["messages"][2]["tool_call_id"] == "1"


async def test_tool_calls_parsed_and_no_auth_without_key():
    def handler(req: httpx.Request) -> httpx.Response:
        assert "authorization" not in req.headers
        assert "tools" not in json.loads(req.content)
        calls = [
            {"id": "a", "function": {"name": "t", "arguments": '{"x": 2}'}},
            {"id": "b", "function": {"name": "t", "arguments": "{oops"}},
            {"id": "c", "function": {"name": "t", "arguments": "[1]"}},
            {"id": "d", "function": {"name": "t", "arguments": None}},
        ]
        return httpx.Response(200, json={"choices": [{"message": {"tool_calls": calls}}]})

    resp = await make(handler, api_key="").complete([Message("user", "q")], [])
    assert [c.args for c in resp.tool_calls] == [
        {"x": 2},
        {"__invalid_json__": "{oops"},
        {"__invalid_json__": "[1]"},
        {},
    ]


@pytest.mark.parametrize(
    "response",
    [httpx.Response(500, text="secret body"), httpx.Response(200, json={"choices": []})],
)
async def test_errors_become_llm_error(response):
    with pytest.raises(LLMError) as ei:
        await make(lambda r: response).complete([Message("user", "q")], [])
    assert "secret" not in str(ei.value)


async def test_timeout_propagates():
    def handler(req):
        raise httpx.ReadTimeout("t")

    with pytest.raises(httpx.TimeoutException):
        await make(handler).complete([Message("user", "q")], [])


def test_factory_builds_and_validates():
    s = Settings(llm_provider="openai_compat", llm_base_url="http://x", llm_model="m")
    assert isinstance(build_llm(s), OpenAICompatLLM)
    with pytest.raises(LLMNotConfigured):
        build_llm(Settings(llm_provider="openai_compat", llm_model="m", llm_base_url=""))


async def test_project_header_sent_when_set():
    seen = {}

    def handler(req: httpx.Request) -> httpx.Response:
        seen["project"] = req.headers.get("openai-project")
        return httpx.Response(200, json={"choices": [{"message": {"content": "ok"}}]})

    client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    llm = OpenAICompatLLM(
        base_url="http://x/v1", model="m", api_key="k", timeout_s=5, project="b1g", client=client
    )
    await llm.complete([Message("user", "q")], [])
    assert seen["project"] == "b1g"


def test_factory_builds_yandex_model_uri():
    base = {"llm_provider": "openai_compat", "llm_base_url": "http://x", "llm_folder_id": "b1g"}
    llm = build_llm(Settings(llm_model="yandexgpt/latest", **base))
    assert llm._model == "gpt://b1g/yandexgpt/latest"
    assert llm._headers["OpenAI-Project"] == "b1g"
    full = build_llm(Settings(llm_model="gpt://other/m/latest", **base))
    assert full._model == "gpt://other/m/latest"
    plain = build_llm(
        Settings(llm_provider="openai_compat", llm_base_url="http://x", llm_model="m")
    )
    assert plain._model == "m" and "OpenAI-Project" not in plain._headers


def test_system_certs_option_builds_client_with_truststore():
    base = {"llm_provider": "openai_compat", "llm_base_url": "http://x", "llm_model": "m"}
    llm = build_llm(Settings(**base, llm_system_certs=True, _env_file=None))
    assert isinstance(llm._client, httpx.AsyncClient)
    assert llm._client.timeout.read == 30.0
