"""Модели HTTP-контракта Go -> Agent (specs/agent-backend-contract.md, §5)."""

from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, SecretStr

ActionStatus = Literal["needs_confirmation", "running", "done", "denied", "failed", "unknown"]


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
    code: str = Field(min_length=1)
    retryable: bool
    message: str = Field(min_length=1)


class ErrorResponse(BaseModel):
    """Ошибка HTTP-уровня (agent-api.yaml#ErrorResponse); request_id=None, если запрос нечитаем."""

    request_id: str | None = None
    error: AgentError


class ChatResponse(BaseModel):
    model_config = ConfigDict(extra="forbid")

    version: Literal["1"] = "1"
    request_id: str
    reply: str = Field(min_length=1)
    actions: list[Action] = Field(default_factory=list)
    sources: list[Source] = Field(default_factory=list)
    error: AgentError | None = None
