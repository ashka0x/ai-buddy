"""Модели HTTP-контракта Go -> Agent (specs/agent-backend-contract.md, §5)."""

from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, SecretStr

ActionStatus = Literal["needs_confirmation", "done", "denied", "failed"]


class User(BaseModel):
    id: str
    role: str
    team_id: str | None = None


class HistoryMessage(BaseModel):
    role: Literal["user", "assistant"]
    content: str


class ExecutionContext(BaseModel):
    """Служебные поля: не попадают ни в промпт, ни в историю, ни в логи."""

    run_token: SecretStr
    rag_scope: list[str] | None = None


class ChatRequest(BaseModel):
    version: Literal["1"] = "1"
    request_id: str
    conversation_id: str
    user: User
    history: list[HistoryMessage] = Field(default_factory=list)
    message: str
    confirmed_action_id: str | None = None
    execution_context: ExecutionContext


class Action(BaseModel):
    id: str
    tool: str
    args: dict[str, Any] = Field(default_factory=dict)
    status: ActionStatus
    result: dict[str, Any] | None = None


class Source(BaseModel):
    id: str
    title: str
    url: str | None = None
    snippet: str
    is_test_data: bool = True


class AgentError(BaseModel):
    code: str
    retryable: bool
    message: str


class ChatResponse(BaseModel):
    model_config = ConfigDict(extra="forbid")

    version: Literal["1"] = "1"
    request_id: str
    reply: str
    actions: list[Action] = Field(default_factory=list)
    sources: list[Source] = Field(default_factory=list)
    error: AgentError | None = None
