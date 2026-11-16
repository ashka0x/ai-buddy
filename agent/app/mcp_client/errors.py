"""Разбор результата MCP-инструмента.

Действия (`prepare_action`, `execute_action`, `get_action`): `structuredContent = {ok, action, error}`
(specs/backend-agent-decisions.md §5). Код ветвится по `ok` и `error.code`, текст не разбирает.
Прочие инструменты без такой оболочки: JSON-объект в text-content, ошибка — `isError`
или `{"error": {...}}`.
"""

import json
from typing import Any

from app.mcp_client.base import ToolResult


def _is_envelope(payload: Any) -> bool:
    return isinstance(payload, dict) and isinstance(payload.get("ok"), bool)


def _parse_envelope(payload: dict[str, Any], is_error: bool) -> ToolResult:
    action = payload.get("action") if isinstance(payload.get("action"), dict) else None
    if payload["ok"] and not is_error:
        return ToolResult(ok=True, data={"action": action} if action else {}, action=action)
    err = payload.get("error")
    err = err if isinstance(err, dict) else {}
    details = err.get("details")
    return ToolResult(
        ok=False,
        code=str(err.get("code") or "tool_error"),
        message=str(err.get("message") or "Ошибка инструмента"),
        retryable=bool(err.get("retryable", False)),
        action=action,
        details=details if isinstance(details, list) else [],
    )


def parse_tool_result(
    is_error: bool, text: str, structured: dict[str, Any] | None = None
) -> ToolResult:
    payload: Any = structured if isinstance(structured, dict) and structured else None
    if payload is None:
        try:
            payload = json.loads(text)
        except (json.JSONDecodeError, TypeError):
            payload = None

    if _is_envelope(payload):
        return _parse_envelope(payload, is_error)
    if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
        err = payload["error"]
        return ToolResult(
            ok=False,
            code=str(err.get("code", "tool_error")),
            message=str(err.get("message", "")),
            retryable=bool(err.get("retryable", False)),
        )
    if is_error:
        return ToolResult(ok=False, code="tool_error", message=text or "Ошибка инструмента")
    if isinstance(payload, dict):
        return ToolResult(ok=True, data=payload)
    return ToolResult(ok=True, data={"value": payload if payload is not None else text})
