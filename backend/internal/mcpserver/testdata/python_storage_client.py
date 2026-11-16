"""Actual agent gateway against Go with PostgreSQL/Redis; secrets arrive on stdin."""

import asyncio
import json
import logging
import sys
from contextlib import AsyncExitStack

import httpx2
from app.mcp_client.client import McpToolGateway


async def main():
    fixture = json.loads(sys.stdin.readline())
    async with AsyncExitStack() as stack:
        gateways = []
        for token in fixture["tokens"]:
            gateway = await stack.enter_async_context(
                McpToolGateway(fixture["url"] + "/mcp", token)
            )
            assert [tool.name for tool in await gateway.list_tools()] == ["get_current_user"]
            gateways.append(gateway)

        async def check_user(index):
            for _ in range(3):
                result = await gateways[index].call_tool("get_current_user", {})
                assert result.ok, "identity tool failed"
                assert result.data == fixture["users"][index], "another user's identity returned"

        await asyncio.gather(check_user(0), check_user(1))
        async with httpx2.AsyncClient(timeout=5) as http:
            for token in [None, "A" * 43, *fixture["sessions"]]:
                headers = {"Authorization": "Bearer " + token} if token else {}
                response = await http.post(fixture["url"] + "/mcp", headers=headers, json={})
                assert response.status_code == 401, "invalid or session token accepted as run_token"

        print("ready", flush=True)
        assert json.loads(await asyncio.to_thread(sys.stdin.readline)) == {"revoked": True}
        result = await gateways[0].call_tool("get_current_user", {})
        assert not result.ok, "revoked token accepted through an open gateway"
        await check_user(1)
    print("passed", flush=True)


if __name__ == "__main__":
    logging.disable(logging.CRITICAL)
    try:
        asyncio.run(main())
    except BaseException as exc:  # noqa: BLE001
        # Do not print exceptions containing HTTP headers or tokens.
        print("Python storage integration failed: " + type(exc).__name__, file=sys.stderr)
        sys.exit(1)
