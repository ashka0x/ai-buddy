import asyncio
import json
import logging
import time
from collections.abc import Awaitable, Callable
from typing import Any

from app.config import Settings
from app.llm.base import LLMClient, Message, ToolCall, ToolSpec
from app.mcp_client.base import ToolGateway, ToolResult
from app.prompts.loader import build_system_message
from app.rag.index import KnowledgeBase, to_source
from app.schemas import Action, AgentError, ChatRequest, ChatResponse, Source

log = logging.getLogger(__name__)

# Коды ошибок — по specs/backend-agent-decisions.md §7; retryable только у llm_*.
USER_MESSAGES = {
    "llm_timeout": "Модель не ответила за отведённое время. Попробуйте ещё раз.",
    "llm_unavailable": "Сервис модели временно недоступен. Попробуйте ещё раз позже.",
    "step_limit": "Не удалось завершить запрос за разумное число шагов. Уточните, пожалуйста, задачу.",
    "tool_error": "Сервис выполнения действий сейчас недоступен. Попробуйте ещё раз позже.",
    "tool_outcome_unknown": "Не удалось узнать, выполнено ли действие. Проверьте его статус, прежде чем повторять запрос.",
    "run_timeout": "Обработка заняла слишком много времени. Проверьте статус действия и повторите запрос.",
}
SEARCH_TOOL = ToolSpec(
    name="search_knowledge",
    description="Поиск по базе знаний (тестовые материалы). Возвращает только доступные пользователю фрагменты.",
    input_schema={
        "type": "object",
        "properties": {"query": {"type": "string"}},
        "required": ["query"],
    },
)
Emit = Callable[[str, dict[str, Any]], Awaitable[None]]

EMPTY_REPLY = "Не удалось сформировать ответ. Попробуйте переформулировать запрос."
RETRYABLE = {"llm_timeout", "llm_unavailable"}


# Идентификаторы пользователя определяет Go по run_token; от модели их не принимаем (AG-ACC-8).
IDENTITY_KEYS = frozenset({"user_id", "team_id", "owner_id"})


def _strip_identity(value: Any) -> Any:
    if isinstance(value, dict):
        return {k: _strip_identity(v) for k, v in value.items() if k not in IDENTITY_KEYS}
    if isinstance(value, list):
        return [_strip_identity(v) for v in value]
    return value


def _failure(
    request: ChatRequest, code: str, actions: list[Action], sources: list[Source] | None = None
) -> ChatResponse:
    reply = USER_MESSAGES[code]
    return ChatResponse(
        request_id=request.request_id,
        reply=reply,
        actions=actions,
        sources=sources or [],
        error=AgentError(code=code, retryable=code in RETRYABLE, message=reply),
    )


_STATUSES = {"needs_confirmation", "running", "done", "denied", "failed", "unknown"}


def _to_action(call: ToolCall, result: ToolResult) -> Action | None:
    """Карточку действия строит код по ответу backend, а не модель.

    ID действия принадлежит Go: если его нет (отказ на prepare_action), карточки нет —
    агент ничего не придумывает, причину объясняет текст ответа.
    """
    if call.name not in ("prepare_action", "execute_action"):
        return None
    data = result.data
    if not result.ok:
        action_id = call.args.get("action_id") if call.name == "execute_action" else None
        if not isinstance(action_id, str) or not action_id:
            return None
        if result.code == "mcp_error":
            # Запрос мог дойти до Go и выполниться: исход неизвестен, а не «failed».
            status = "unknown"
        else:
            status = "denied" if result.code == "policy_denied" else "failed"
        return Action(
            id=action_id,
            tool="execute_action",
            status=status,
            result={"code": result.code, "message": result.message},
        )
    action_id = data.get("action_id") or call.args.get("action_id")
    if not isinstance(action_id, str) or not action_id:
        return None
    status = data.get("status")
    if status not in _STATUSES:
        status = "unknown"
    kind = data.get("kind") or call.args.get("kind") or call.name
    return Action(
        id=action_id,
        tool=str(kind),
        args=data.get("args") or {},
        status=status,
        result=data.get("result"),
    )


def _tool_message(call: ToolCall, result: ToolResult) -> Message:
    body = result.data if result.ok else {"error": {"code": result.code, "message": result.message}}
    return Message(role="tool", content=json.dumps(body, ensure_ascii=False), tool_call_id=call.id)


def _search(
    kb: KnowledgeBase, request: ChatRequest, call: ToolCall
) -> tuple[ToolResult, list[Source]]:
    query = call.args.get("query")
    if not isinstance(query, str) or not query.strip():
        return ToolResult(ok=False, code="invalid_args", message="Нужен непустой query"), []
    hits = kb.search(request.user, query)
    found = [{"source_id": c.id, "title": c.title, "text": c.text} for c in hits]
    return ToolResult(ok=True, data={"results": found}), [to_source(c) for c in hits]


async def run_agent(
    request: ChatRequest,
    llm: LLMClient,
    gateway: ToolGateway,
    settings: Settings,
    kb: KnowledgeBase | None = None,
    emit: Emit | None = None,
) -> ChatResponse:
    async def notify(event: str, data: dict[str, Any]) -> None:
        if emit is not None:
            await emit(event, {"version": "1", "request_id": request.request_id, **data})

    deadline = time.monotonic() + settings.agent_budget_s
    try:
        tools = await gateway.list_tools()
    except Exception as exc:
        log.warning("MCP list_tools failed: %s", type(exc).__name__)
        return _failure(request, "tool_error", [])
    known = {t.name for t in tools}
    if kb is not None:
        tools = [*tools, SEARCH_TOOL]
        known.add(SEARCH_TOOL.name)

    messages = [Message("system", build_system_message(request.user, request.confirmed_action_id))]
    messages += [Message(m.role, m.content) for m in request.history]
    if request.message:  # при продолжении после подтверждения user-хода нет
        messages.append(Message("user", request.message))
    actions: list[Action] = []
    sources: dict[str, Source] = {}
    mcp_calls = 0

    for _ in range(settings.agent_max_iterations):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return _failure(request, "run_timeout", actions, list(sources.values()))
        budget_binds = remaining <= settings.llm_timeout_s
        await notify("status", {"stage": "thinking"})
        try:
            resp = await asyncio.wait_for(
                llm.complete(messages, tools), min(settings.llm_timeout_s, remaining)
            )
        except TimeoutError:
            return _failure(
                request,
                "run_timeout" if budget_binds else "llm_timeout",
                actions,
                list(sources.values()),
            )
        except Exception as exc:
            log.warning("LLM failed: %s", type(exc).__name__)
            return _failure(request, "llm_unavailable", actions, list(sources.values()))

        if not resp.tool_calls:
            return ChatResponse(
                request_id=request.request_id,
                reply=(resp.text or "").strip() or EMPTY_REPLY,
                actions=actions,
                sources=list(sources.values()),
            )

        messages.append(Message("assistant", resp.text or "", tool_calls=resp.tool_calls))
        for call in resp.tool_calls:
            call = ToolCall(call.id, call.name, _strip_identity(call.args))
            if call.name == SEARCH_TOOL.name and kb is not None:
                await notify("status", {"stage": "retrieving"})
                result, found = _search(kb, request, call)
                sources.update({s.id: s for s in found})
            elif call.name not in known:
                result = ToolResult(
                    ok=False, code="unknown_tool", message=f"Инструмент {call.name} не существует"
                )
            elif call.name == "execute_action" and (
                request.confirmed_action_id is None
                or call.args.get("action_id") != request.confirmed_action_id
            ):
                # Исполнять можно только то, что пользователь подтвердил в Go.
                result = ToolResult(
                    ok=False, code="not_confirmed", message="Это действие не подтверждено"
                )
            else:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    return _failure(request, "run_timeout", actions, list(sources.values()))
                if mcp_calls >= settings.agent_max_mcp_calls:
                    return _failure(request, "step_limit", actions, list(sources.values()))
                mcp_calls += 1
                await notify("status", {"stage": "calling_tool"})
                result = await gateway.call_tool(
                    call.name, call.args, min(settings.mcp_timeout_s, remaining)
                )
            action = None if result.code == "not_confirmed" else _to_action(call, result)
            if action is not None:
                actions.append(action)
                await notify("action", {"action": action.model_dump(mode="json")})
            messages.append(_tool_message(call, result))
            if call.name == "execute_action" and action and action.status == "unknown":
                # Исход неизвестен: повторный execute запрещён, модель не зовём.
                return _failure(request, "tool_outcome_unknown", actions, list(sources.values()))

    return _failure(request, "step_limit", actions, list(sources.values()))
