"""Мок MCP-сервера backend: Streamable HTTP, проверка Bearer-токена, запись вызовов.

Запуск вручную: `uv run python -m tests.mock_mcp.server` (порт 8080, токен `dev-token`).
"""

import os
import socket
import threading
import time
from dataclasses import dataclass, field
from typing import Any

import uvicorn
from mcp.server.mcpserver import Context, MCPServer
from starlette.responses import JSONResponse


@dataclass
class MockBackend:
    valid_tokens: set[str]
    calls: list[dict[str, Any]] = field(default_factory=list)  # {token, tool, args}
    actions: dict[str, dict[str, Any]] = field(default_factory=dict)


def _error(code: str, message: str, retryable: bool = False) -> dict[str, Any]:
    return {"error": {"code": code, "message": message, "retryable": retryable}}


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


def build_app(backend: MockBackend):
    srv = MCPServer("mock-backend")

    @srv.tool()
    async def prepare_action(kind: str, args: dict, ctx: Context) -> dict[str, Any]:
        """Подготовить действие (черновик). Вернёт action_id и needs_confirmation."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "prepare_action", "args": args, "kind": kind}
        )
        if kind == "forbidden_kind":
            return _error("policy_denied", "Операция недоступна для вашей роли")
        if kind == "create_leave" and "date" not in args:
            return _error("invalid_args", "Не указана дата отгула")
        action_id = f"act-{len(backend.actions) + 1}"
        backend.actions[action_id] = {"kind": kind, "args": args}
        return {"action_id": action_id, "status": "needs_confirmation", "kind": kind, "args": args}

    @srv.tool()
    async def execute_action(action_id: str, ctx: Context) -> dict[str, Any]:
        """Исполнить подтверждённое действие по action_id."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "execute_action", "args": {"action_id": action_id}}
        )
        action = backend.actions.get(action_id)
        if action is None:
            return _error("invalid_args", f"Действие {action_id} не найдено")
        return {
            "action_id": action_id,
            "status": "done",
            "result": {"request_id": "req-101", "status": "pending"},
        }

    @srv.tool()
    async def get_current_user(ctx: Context) -> dict[str, Any]:
        """Кто вызывает: id, role, team_id из проверенного токена."""
        backend.calls.append({"token": _token(ctx), "tool": "get_current_user", "args": {}})
        return {"id": "u-1", "role": "intern", "team_id": "t-3"}

    @srv.tool()
    async def get_action(action_id: str, ctx: Context) -> dict[str, Any]:
        """Состояние действия владельца."""
        backend.calls.append(
            {"token": _token(ctx), "tool": "get_action", "args": {"action_id": action_id}}
        )
        action = backend.actions.get(action_id)
        if action is None:
            return _error("invalid_args", f"Действие {action_id} не найдено")
        return {"action_id": action_id, "status": "needs_confirmation", "kind": action["kind"]}

    app = srv.streamable_http_app(stateless_http=True)
    app.add_middleware(_BearerAuth, backend=backend)
    return app


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def start_in_thread(backend: MockBackend, port: int | None = None):
    """Поднимает мок в фоновом потоке. Возвращает (url, остановить)."""
    port = port or free_port()
    server = uvicorn.Server(uvicorn.Config(build_app(backend), port=port, log_level="warning"))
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
    uvicorn.run(
        build_app(be),
        host=os.environ.get("MOCK_HOST", "127.0.0.1"),
        port=int(os.environ.get("MOCK_PORT", "8080")),
    )
