"""Мок MCP-сервера backend: Streamable HTTP, проверка Bearer-токена, запись вызовов.

Запуск вручную: `uv run python -m tests.mock_mcp.server` (порт 8080, токен `dev-token`).
"""

import json
import os
import socket
import threading
import time
from dataclasses import dataclass, field
from typing import Any

import uvicorn
from mcp.server.mcpserver import Context, MCPServer
from mcp.server.transport_security import TransportSecuritySettings
from mcp.types import CallToolResult, TextContent
from starlette.responses import JSONResponse


@dataclass
class MockBackend:
    valid_tokens: set[str]
    calls: list[dict[str, Any]] = field(default_factory=list)  # {token, tool, args}
    actions: dict[str, dict[str, Any]] = field(default_factory=dict)


def _envelope(
    ok: bool,
    action: dict[str, Any] | None = None,
    error: dict[str, Any] | None = None,
) -> CallToolResult:
    """Оболочка результата как у Go: structuredContent {ok, action, error} + дубль в text."""
    body = {"ok": ok, "action": action, "error": error}
    return CallToolResult(
        is_error=not ok,
        structured_content=body,
        content=[TextContent(type="text", text=json.dumps(body, ensure_ascii=False))],
    )


def _error(code: str, message: str, details: list | None = None, action: dict | None = None):
    err = {"code": code, "message": message, "retryable": False, "details": details or []}
    return _envelope(False, action=action, error=err)


def _card(action_id: str, rec: dict[str, Any], status: str, result: dict | None = None) -> dict:
    return {
        "id": action_id,
        "kind": rec["kind"],
        "tool": "execute_action",
        "args": rec["args"],
        "status": status,
        "result": result,
    }


class _BearerAuth:
    """Чистый ASGI-middleware: неизвестный токен -> 401, как это сделает Go."""

    def __init__(self, app, backend: MockBackend):
        self.app, self.backend = app, backend

    async def __call__(self, scope, receive, send):
        if scope["type"] == "http":
            header = dict(scope["headers"]).get(b"authorization", b"").decode()
            token = header.removeprefix("Bearer ").strip() if header.startswith("Bearer ") else ""
            if token not in self.backend.valid_tokens:
                resp = JSONResponse({"error": "unauthorized"}, status_code=401)
                return await resp(scope, receive, send)
        await self.app(scope, receive, send)


def _token(ctx: Context) -> str:
    req = ctx.request_context.request
    return req.headers.get("authorization", "").removeprefix("Bearer ").strip() if req else ""


def build_app(backend: MockBackend, allowed_hosts: list[str] | None = None):
    srv = MCPServer("mock-backend")

    @srv.tool()
    async def prepare_action(kind: str, args: dict, ctx: Context) -> CallToolResult:
        """Подготовить действие (черновик). Вернёт карточку со статусом needs_confirmation."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "prepare_action", "args": args, "kind": kind}
        )
        if kind == "forbidden_kind":
            return _error("permission_denied", "Недостаточно прав для этого действия.")
        if kind == "create_leave" and "date" not in args:
            return _error(
                "invalid_arguments",
                "Проверь параметры действия.",
                [{"field": "args.date", "code": "required", "message": "Укажи дату отгула."}],
            )
        action_id = f"act-{len(backend.actions) + 1}"
        backend.actions[action_id] = {"kind": kind, "args": args}
        return _envelope(True, _card(action_id, backend.actions[action_id], "needs_confirmation"))

    @srv.tool()
    async def execute_action(action_id: str, ctx: Context) -> CallToolResult:
        """Исполнить подтверждённое действие по action_id."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "execute_action", "args": {"action_id": action_id}}
        )
        rec = backend.actions.get(action_id)
        if rec is None:
            return _error("action_not_found", "Действие не найдено.")
        if rec["kind"] == "unknown_outcome_kind":
            return _error(
                "outcome_unknown",
                "Исход неизвестен.",
                action=_card(action_id, rec, "unknown"),
            )
        result = {"request_id": "req-101", "status": "pending"}
        return _envelope(True, _card(action_id, rec, "done", result))

    @srv.tool()
    async def get_current_user(ctx: Context) -> dict[str, Any]:
        """Кто вызывает: id, role, team_id из проверенного токена."""
        backend.calls.append({"token": _token(ctx), "tool": "get_current_user", "args": {}})
        return {"id": "u-1", "role": "intern", "team_id": "t-3"}

    @srv.tool()
    async def get_action(action_id: str, ctx: Context) -> CallToolResult:
        """Состояние действия владельца."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "get_action", "args": {"action_id": action_id}}
        )
        rec = backend.actions.get(action_id)
        if rec is None:
            return _error("action_not_found", "Действие не найдено.")
        return _envelope(True, _card(action_id, rec, "needs_confirmation"))

    # Защита MCP SDK от DNS rebinding проверяет заголовок Host: в сети compose он «mock-backend:8080»,
    # поэтому разрешённые адреса задаются явно (MOCK_ALLOWED_HOSTS), а защита остаётся включённой.
    security = (
        TransportSecuritySettings(enable_dns_rebinding_protection=True, allowed_hosts=allowed_hosts)
        if allowed_hosts
        else None
    )
    app = srv.streamable_http_app(stateless_http=True, transport_security=security)
    app.add_middleware(_BearerAuth, backend=backend)
    return app


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def start_in_thread(
    backend: MockBackend, port: int | None = None, allowed_hosts: list[str] | None = None
):
    """Поднимает мок в фоновом потоке. Возвращает (url, остановить)."""
    port = port or free_port()
    server = uvicorn.Server(uvicorn.Config(build_app(backend, allowed_hosts), port=port, log_level="warning"))
    thread = threading.Thread(target=server.run, daemon=True)
    thread.start()
    while not server.started:
        time.sleep(0.02)

    def stop() -> None:
        server.should_exit = True
        thread.join(timeout=5)

    return f"http://127.0.0.1:{port}/mcp", stop


if __name__ == "__main__":
    # В Docker Compose: MOCK_HOST=0.0.0.0. Локально по умолчанию только localhost.
    be = MockBackend(valid_tokens={"dev-token"})
    hosts = [h.strip() for h in os.environ.get("MOCK_ALLOWED_HOSTS", "").split(",") if h.strip()]
    uvicorn.run(
        build_app(be, hosts or None),
        host=os.environ.get("MOCK_HOST", "127.0.0.1"),
        port=int(os.environ.get("MOCK_PORT", "8080")),
    )
