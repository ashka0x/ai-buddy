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


OUTCOME_UNKNOWN_CODES = {"mcp_error", "outcome_unknown"}
_STATUSES = {"needs_confirmation", "running", "done", "denied", "failed", "unknown"}


def _to_action(call: ToolCall, result: ToolResult, known_kinds: dict[str, str]) -> Action | None:
    """Карточка — это structuredContent.action от Go, перенесённый без изменений.

    ID и kind принадлежат Go: нет action (отказ, неверные аргументы, чужой ID) — карточки нет,
    агент ничего не придумывает, причину объясняет текст ответа.
    """
    if call.name not in ("prepare_action", "execute_action"):
        return None
    raw = result.action
    if isinstance(raw, dict):
        action_id, kind = raw.get("id"), raw.get("kind")
        if not (isinstance(action_id, str) and action_id and isinstance(kind, str) and kind):
            return None
        status = raw.get("status")
        res = raw.get("result")
        return Action(
            id=action_id,
            kind=kind,
            args=raw.get("args") if isinstance(raw.get("args"), dict) else {},
            status=status if status in _STATUSES else "unknown",
            result=res if isinstance(res, dict) else None,
        )
    if call.name == "execute_action" and not result.ok and result.code == "mcp_error":
        # Запрос мог дойти до Go и выполниться: исход неизвестен. kind берём только из
        # карточки этого же обращения — выдумывать его нельзя.
        action_id = call.args.get("action_id")
        kind = known_kinds.get(action_id) if isinstance(action_id, str) else None
        if kind:
            return Action(id=action_id, kind=kind, status="unknown")
    return None


def _tool_message(call: ToolCall, result: ToolResult) -> Message:
    if result.ok:
        body = result.data
    else:
        error: dict[str, Any] = {"code": result.code, "message": result.message}
        if result.details:
            error["details"] = result.details
        body = {"error": error}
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
            action = (
                None
                if result.code == "not_confirmed"
                else _to_action(call, result, {a.id: a.kind for a in actions})
            )
            if action is not None:
                for i, old in enumerate(actions):
                    if old.id == action.id:  # новое состояние того же действия заменяет карточку
                        actions[i] = action
                        break
                else:
                    actions.append(action)
                await notify("action", {"action": action.model_dump(mode="json")})
            messages.append(_tool_message(call, result))
            outcome_unknown = (action is not None and action.status == "unknown") or (
                not result.ok and result.code in OUTCOME_UNKNOWN_CODES
            )
            if call.name == "execute_action" and outcome_unknown:
                # Исход неизвестен: повторный execute запрещён, модель не зовём.
                return _failure(request, "tool_outcome_unknown", actions, list(sources.values()))

    return _failure(request, "step_limit", actions, list(sources.values()))
