"""Interop test for the MCP 2026 client path proposed for the agent gateway."""

import asyncio
from contextlib import AsyncExitStack
from importlib.metadata import version
import json
import logging
import sys

import httpx2
from mcp import Client
from mcp.client.streamable_http import streamable_http_client

stage = "startup"


def exception_kinds(exc):
    result = [type(exc).__name__]
    if isinstance(exc, AssertionError):
        result.append(str(exc))  # Только наши фиксированные сообщения assert.
    response = getattr(exc, "response", None)
    if response is not None:
        result.append(f"HTTP {response.status_code}")
    error = getattr(exc, "error", None)
    if error is not None:
        result.append(f"MCP code {error.code}: {error.message}")
    for child in getattr(exc, "exceptions", ()):
        result.extend(exception_kinds(child))
    return result


async def current_user(session, expected_id, expected_team):
    result = await session.call_tool("get_current_user", {})
    assert not result.is_error, "get_current_user returned a tool error"
    expected = {"id": expected_id, "role": "intern", "team_id": expected_team}
    assert result.structured_content == expected, "incorrect structured user"
    assert len(result.content) == 1, "missing JSON text copy"
    assert json.loads(result.content[0].text) == expected, "incorrect text user"


async def main():
    global stage
    assert version("mcp") == "2.3.0", "test requires mcp==2.3.0"
    fixture = json.loads(sys.stdin.readline())
    url, tokens = fixture["url"], fixture["tokens"]
    async with AsyncExitStack() as stack:
        sessions, protocols = [], []
        for token in tokens:
            http = await stack.enter_async_context(httpx2.AsyncClient(
                headers={"Authorization": f"Bearer {token}"}, timeout=5,
            ))
            stage = "discover"
            # Вход в SDK и выход из него остаются в одной asyncio-задаче.
            async with asyncio.timeout(5):
                client = await stack.enter_async_context(Client(
                    streamable_http_client(url, http_client=http), cache=None,
                ))
            session = client.session
            protocols.append(client.protocol_version)
            assert client.protocol_version == "2026-07-28", "incorrect MCP revision"
            stage = "list_tools"
            tools = await session.list_tools()
            assert [tool.name for tool in tools.tools] == ["get_current_user"]
            sessions.append(session)

        async def check_user(index):
            for _ in range(5):
                await current_user(sessions[index], f"u-{index + 1}", f"team-{'ab'[index]}")

        stage = "parallel tool calls"
        await asyncio.gather(check_user(0), check_user(1))
        async with httpx2.AsyncClient(timeout=5) as http:
            for headers in (
                {}, {"Authorization": "Bearer " + "A" * 43},
                {"Authorization": "Bearer " + fixture["expired_token"]},
            ):
                response = await http.post(url, headers=headers, json={})
                assert response.status_code == 401, "missing/unknown/expired token accepted"

        print(json.dumps({"phase": "ready", "protocols": protocols}), flush=True)
        control = json.loads(await asyncio.to_thread(sys.stdin.readline))
        assert control == {"revoked": True}

        # Уже открытый SDK-клиент также обязан потерять доступ после отзыва.
        denied = False
        try:
            async with asyncio.timeout(5):
                result = await sessions[0].call_tool("get_current_user", {})
                denied = bool(result.is_error)
        except TimeoutError:
            raise AssertionError("revoked SDK call timed out") from None
        except Exception:
            denied = True
        assert denied, "revoked token still works through an initialized SDK client"
        async with httpx2.AsyncClient(timeout=5) as http:
            response = await http.post(url, json={}, headers={
                "Authorization": f"Bearer {tokens[0]}"
            })
            assert response.status_code == 401, "revoked token must return HTTP 401"
        await current_user(sessions[1], "u-2", "team-b")
    print(json.dumps({"phase": "passed"}), flush=True)


if __name__ == "__main__":
    logging.disable(logging.CRITICAL)
    try:
        asyncio.run(main())
    except BaseException as exc:
        # Не печатаем запросы или fixture с секретами даже при падении.
        print(f"Python MCP interop failed at {stage}: {exception_kinds(exc)}", file=sys.stderr)
        sys.exit(1)
