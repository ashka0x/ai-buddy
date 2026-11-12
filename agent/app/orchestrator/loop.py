import asyncio
import json
import logging
import time

from app.config import Settings
from app.llm.base import LLMClient, LLMError, Message, ToolCall
from app.mcp_client.base import ToolGateway, ToolResult
from app.prompts.loader import build_system_message
from app.schemas import Action, AgentError, ChatRequest, ChatResponse

log = logging.getLogger(__name__)

USER_MESSAGES = {
    "llm_timeout": "Модель не ответила за отведённое время. Попробуйте ещё раз.",
    "llm_error": "Сервис модели временно недоступен. Попробуйте ещё раз позже.",
    "iteration_limit": "Не удалось завершить запрос за разумное число шагов. Уточните, пожалуйста, задачу.",
    "mcp_error": "Сервис выполнения действий сейчас недоступен. Попробуйте ещё раз позже.",
    "budget_exceeded": "Обработка заняла слишком много времени. Проверьте статус действия и повторите запрос.",
}


def _failure(
    request: ChatRequest, code: str, retryable: bool, actions: list[Action]
) -> ChatResponse:
    reply = USER_MESSAGES[code]
    return ChatResponse(
        request_id=request.request_id,
        reply=reply,
        actions=actions,
        error=AgentError(code=code, retryable=retryable, message=reply),
    )


def _to_action(call: ToolCall, result: ToolResult) -> Action:
    """Карточку действия строит код по ответу backend, а не модель."""
    if not result.ok:
        status = "denied" if result.code == "policy_denied" else "failed"
        return Action(
            id=call.id,
            tool=call.name,
            args=call.args,
            status=status,
            result={"code": result.code, "message": result.message},
        )
    data = result.data
    if call.name == "prepare_action":
        return Action(
            id=str(data.get("action_id", call.id)),
            tool=str(data.get("tool", call.args.get("tool", call.name))),
            args=data.get("args", call.args.get("args", {})),
            status=data.get("status", "needs_confirmation"),
        )
    if call.name == "execute_action":
        return Action(
            id=str(data.get("action_id", call.id)),
            tool=call.name,
            args=call.args,
            status=data.get("status", "done"),
            result=data.get("result"),
        )
    return Action(id=call.id, tool=call.name, args=call.args, status="done", result=data)


def _tool_message(call: ToolCall, result: ToolResult) -> Message:
    body = result.data if result.ok else {"error": {"code": result.code, "message": result.message}}
    return Message(role="tool", content=json.dumps(body, ensure_ascii=False), tool_call_id=call.id)


async def run_agent(
    request: ChatRequest, llm: LLMClient, gateway: ToolGateway, settings: Settings
) -> ChatResponse:
    deadline = time.monotonic() + settings.agent_budget_s
    try:
        tools = await gateway.list_tools()
    except Exception as exc:
        log.warning("MCP list_tools failed: %s", type(exc).__name__)
        return _failure(request, "mcp_error", True, [])
    known = {t.name for t in tools}

    messages = [Message("system", build_system_message(request.user, request.confirmed_action_id))]
    messages += [Message(m.role, m.content) for m in request.history]
    messages.append(Message("user", request.message))
    actions: list[Action] = []

    for _ in range(settings.agent_max_iterations):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return _failure(request, "budget_exceeded", False, actions)
        budget_binds = remaining <= settings.llm_timeout_s
        try:
            resp = await asyncio.wait_for(
                llm.complete(messages, tools), min(settings.llm_timeout_s, remaining)
            )
        except TimeoutError:
            code = "budget_exceeded" if budget_binds else "llm_timeout"
            return _failure(request, code, code == "llm_timeout", actions)
        except Exception as exc:
            log.warning("LLM failed: %s", type(exc).__name__)
            return _failure(request, "llm_error", isinstance(exc, LLMError), actions)

        if not resp.tool_calls:
            return ChatResponse(
                request_id=request.request_id, reply=resp.text or "", actions=actions
            )

        messages.append(Message("assistant", resp.text or "", tool_calls=resp.tool_calls))
        for call in resp.tool_calls:
            if call.name not in known:
                result = ToolResult(
                    ok=False, code="unknown_tool", message=f"Инструмент {call.name} не существует"
                )
            else:
                result = await gateway.call_tool(call.name, call.args)
            actions.append(_to_action(call, result))
            messages.append(_tool_message(call, result))

    return _failure(request, "iteration_limit", False, actions)
