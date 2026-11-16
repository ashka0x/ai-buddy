import json

import pytest

from app.mcp_client.base import McpConnectionError
from app.mcp_client.client import McpToolGateway
from app.mcp_client.errors import parse_tool_result
from tests.conftest import TOKEN_A


async def test_list_tools(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        names = {t.name for t in await gw.list_tools()}
    assert {"prepare_action", "execute_action"} <= names


async def test_prepare_action_ok_and_token_recorded(mcp_url, backend):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool(
            "prepare_action", {"kind": "create_leave", "args": {"date": "2026-12-01"}}
        )
    assert res.ok and res.action["status"] == "needs_confirmation"
    assert res.action["kind"] == "create_leave" and res.action["tool"] == "execute_action"
    assert backend.calls[0]["token"] == TOKEN_A


async def test_policy_denied(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool("prepare_action", {"kind": "forbidden_kind", "args": {}})
    assert not res.ok and res.code == "permission_denied" and res.action is None


async def test_invalid_args(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool("prepare_action", {"kind": "create_leave", "args": {}})
    assert not res.ok and res.code == "invalid_arguments" and res.action is None
    assert res.details[0]["field"] == "args.date"


async def test_unknown_tool_is_reported_not_raised(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool("no_such_tool", {})
    assert not res.ok


async def test_bad_token_rejected(mcp_url):
    with pytest.raises(McpConnectionError):
        async with McpToolGateway(mcp_url, "wrong-token"):
            pass


async def test_unreachable_server():
    with pytest.raises(McpConnectionError):
        async with McpToolGateway("http://127.0.0.1:1/mcp", TOKEN_A, timeout_s=2):
            pass


def test_parse_tool_result_variants():
    assert parse_tool_result(False, json.dumps({"a": 1})).data == {"a": 1}
    assert parse_tool_result(False, "plain").data == {"value": "plain"}
    assert parse_tool_result(True, "boom").code == "tool_error"
    err = parse_tool_result(
        False, json.dumps({"error": {"code": "x", "message": "m", "retryable": True}})
    )
    assert (err.code, err.message, err.retryable) == ("x", "m", True)


async def test_call_tool_transport_failure_is_mcp_error(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:

        async def boom(*a, **kw):
            raise ConnectionError("lost")

        gw._session.call_tool = boom
        res = await gw.call_tool("prepare_action", {})
    assert not res.ok and res.code == "mcp_error" and res.retryable


async def test_envelope_execute_not_found_and_unknown_outcome(mcp_url, backend):
    backend.actions["act-9"] = {"kind": "unknown_outcome_kind", "args": {}}
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        missing = await gw.call_tool("execute_action", {"action_id": "nope"})
        unknown = await gw.call_tool("execute_action", {"action_id": "act-9"})
        got = await gw.call_tool("get_action", {"action_id": "act-9"})
    assert missing.code == "action_not_found" and missing.action is None
    assert unknown.code == "outcome_unknown" and unknown.action["status"] == "unknown"
    assert got.ok and got.action["id"] == "act-9"


def test_envelope_success_and_error_branches():
    act = {"id": "a", "kind": "k", "tool": "execute_action", "args": {}, "status": "done"}
    ok = parse_tool_result(False, "", {"ok": True, "action": act, "error": None})
    assert ok.ok and ok.action == act
    err = {"code": "permission_denied", "message": "m", "retryable": False, "details": []}
    denied = parse_tool_result(True, "", {"ok": False, "action": None, "error": err})
    assert (denied.ok, denied.code, denied.action, denied.details) == (
        False,
        "permission_denied",
        None,
        [],
    )


def test_envelope_isError_wins_and_broken_error_is_safe():
    # isError=true при ok=true — не успех; error без полей не роняет разбор
    res = parse_tool_result(True, "", {"ok": True, "action": None, "error": None})
    assert not res.ok and res.code == "tool_error"
    broken = parse_tool_result(True, "", {"ok": False, "action": "x", "error": "oops"})
    assert broken.code == "tool_error" and broken.action is None and broken.details == []


def test_envelope_is_read_from_text_when_structured_missing():
    body = json.dumps(
        {
            "ok": False,
            "action": None,
            "error": {
                "code": "invalid_arguments",
                "message": "m",
                "details": [{"field": "args.x"}],
            },
        }
    )
    res = parse_tool_result(True, body)
    assert res.code == "invalid_arguments" and res.details == [{"field": "args.x"}]


def test_mock_accepts_configured_host_and_rejects_others():
    # Мок за именем сервиса compose: Host=mock-backend:<порт> разрешён только явно (421 иначе).
    import httpx2

    from tests.mock_mcp.server import MockBackend, start_in_thread

    for hosts, rejected in ((["mock-backend:8080"], False), (["other:1"], True)):
        url, stop = start_in_thread(MockBackend(valid_tokens={"t"}), allowed_hosts=hosts)
        try:
            r = httpx2.post(
                url,
                json={},
                headers={
                    "Host": "mock-backend:8080",
                    "Accept": "application/json, text/event-stream",
                    "Authorization": "Bearer t",
                },
            )
        finally:
            stop()
        assert (r.status_code == 421) is rejected


@pytest.fixture
async def hanging_server():
    """TCP-сервер, который принимает соединение и молчит: подключение зависает."""
    import asyncio

    conns = []

    async def handle(reader, writer):
        conns.append(writer)
        await asyncio.sleep(3600)

    server = await asyncio.start_server(handle, "127.0.0.1", 0)
    port = server.sockets[0].getsockname()[1]
    yield f"http://127.0.0.1:{port}/mcp"
    for w in conns:
        w.close()
    server.close()


async def test_connect_timeout_is_connection_error(hanging_server):
    import asyncio

    task = asyncio.current_task()
    with pytest.raises(McpConnectionError):
        async with McpToolGateway(hanging_server, TOKEN_A, timeout_s=0.5):
            pass
    assert task.cancelling() == 0


async def test_external_cancel_during_connect_propagates(hanging_server):
    import asyncio

    async def run():
        async with McpToolGateway(hanging_server, TOKEN_A, timeout_s=30):
            pass

    t = asyncio.create_task(run())
    await asyncio.sleep(0.3)
    t.cancel()
    with pytest.raises(asyncio.CancelledError):
        await t


async def test_external_cancel_inside_context_closes_client(mcp_url):
    import asyncio

    entered = asyncio.Event()

    async def run():
        async with McpToolGateway(mcp_url, TOKEN_A) as gw:
            await gw.list_tools()
            entered.set()
            await asyncio.sleep(3600)

    t = asyncio.create_task(run())
    await asyncio.wait_for(entered.wait(), 5)
    t.cancel()
    with pytest.raises(asyncio.CancelledError):
        await t
