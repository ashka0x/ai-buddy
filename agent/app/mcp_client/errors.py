"""Разбор результата MCP-инструмента.

Соглашение (предложение, согласовать с backend): успех — JSON-объект в text-content;
отказ — {"error": {"code": ..., "message": ..., "retryable": bool}} либо is_error=True.
"""

import json
from typing import Any

from app.mcp_client.base import ToolResult

DENIED_CODES = {"policy_denied"}


def parse_tool_result(is_error: bool, text: str) -> ToolResult:
    try:
        payload: Any = json.loads(text)
    except (json.JSONDecodeError, TypeError):
        payload = None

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
