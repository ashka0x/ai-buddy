"""Клиент OpenAI-совместимого Chat Completions API (OpenAI, OpenRouter, Yandex AI Studio, vLLM, Ollama)."""

import json
from typing import Any

import httpx

from app.llm.base import LLMError, LLMResponse, Message, ToolCall, ToolSpec


def _to_wire(m: Message) -> dict[str, Any]:
    if m.role == "tool":
        return {"role": "tool", "tool_call_id": m.tool_call_id, "content": m.content}
    wire: dict[str, Any] = {"role": m.role, "content": m.content}
    if m.tool_calls:
        wire["tool_calls"] = [
            {
                "id": c.id,
                "type": "function",
                "function": {"name": c.name, "arguments": json.dumps(c.args, ensure_ascii=False)},
            }
            for c in m.tool_calls
        ]
    return wire


def _tool_wire(t: ToolSpec) -> dict[str, Any]:
    return {
        "type": "function",
        "function": {"name": t.name, "description": t.description, "parameters": t.input_schema},
    }


def _parse_call(raw: dict[str, Any]) -> ToolCall:
    fn = raw["function"]
    args = fn.get("arguments") or "{}"
    try:
        parsed = json.loads(args) if isinstance(args, str) else args
    except json.JSONDecodeError:
        parsed = {"__invalid_json__": args}  # backend отклонит как invalid_args
    if not isinstance(parsed, dict):
        parsed = {"__invalid_json__": args}
    return ToolCall(id=raw["id"], name=fn["name"], args=parsed)


class OpenAICompatLLM:
    def __init__(
        self,
        *,
        base_url: str,
        model: str,
        api_key: str,
        timeout_s: float,
        project: str = "",
        client: httpx.AsyncClient | None = None,
    ) -> None:
        self._url = base_url.rstrip("/") + "/chat/completions"
        self._model = model
        self._headers = {"Authorization": f"Bearer {api_key}"} if api_key else {}
        if project:
            self._headers["OpenAI-Project"] = project
        self._client = client or httpx.AsyncClient(timeout=timeout_s)

    async def complete(self, messages: list[Message], tools: list[ToolSpec]) -> LLMResponse:
        body: dict[str, Any] = {
            "model": self._model,
            "messages": [_to_wire(m) for m in messages],
            "temperature": 0.2,
        }
        if tools:
            body["tools"] = [_tool_wire(t) for t in tools]
        try:
            r = await self._client.post(self._url, json=body, headers=self._headers)
            r.raise_for_status()
            msg = r.json()["choices"][0]["message"]
            calls = [_parse_call(c) for c in msg.get("tool_calls") or []]
            return LLMResponse(text=msg.get("content"), tool_calls=calls)
        except httpx.TimeoutException:
            raise
        except (httpx.HTTPError, KeyError, IndexError, TypeError, ValueError) as exc:
            # без тела ответа и заголовков: там могут быть данные пользователя
            raise LLMError(type(exc).__name__) from exc
