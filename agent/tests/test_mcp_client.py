import json

import pytest

from app.mcp_client.base import McpConnectionError
from app.mcp_client.client import McpToolGateway
from app.mcp_client.errors import parse_tool_result
from tests.conftest import TOKEN_A


async def test_list_tools(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        names = {t.name for t in await gw.list_tools()}
    assert names == {"prepare_action", "execute_action"}


async def test_prepare_action_ok_and_token_recorded(mcp_url, backend):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool(
            "prepare_action", {"tool": "create_leave", "args": {"date": "2026-12-01"}}
        )
    assert res.ok and res.data["status"] == "needs_confirmation"
    assert backend.calls[0]["token"] == TOKEN_A


async def test_policy_denied(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool("prepare_action", {"tool": "forbidden_tool", "args": {}})
    assert not res.ok and res.code == "policy_denied"


async def test_invalid_args(mcp_url):
    async with McpToolGateway(mcp_url, TOKEN_A) as gw:
        res = await gw.call_tool("prepare_action", {"tool": "create_leave", "args": {}})
    assert not res.ok and res.code == "invalid_args"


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
