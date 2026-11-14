"""Модели HTTP-контракта Go -> Agent (specs/agent-backend-contract.md, §5)."""

from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field, SecretStr, model_validator

ActionStatus = Literal["needs_confirmation", "running", "done", "denied", "failed", "unknown"]


MAX_TEXT = 8000
MAX_HISTORY = 20


class User(BaseModel):
    id: str = Field(min_length=1)
    role: Literal["intern", "mentor", "admin"]
    team_id: str | None = Field(default=None, min_length=1)
    attributes: dict[str, str] = Field(default_factory=dict)


class HistoryMessage(BaseModel):
    role: Literal["user", "assistant"]
    content: str = Field(max_length=MAX_TEXT)


class ExecutionContext(BaseModel):
    """Служебные поля: не попадают ни в промпт, ни в историю, ни в логи."""

    run_token: SecretStr


class ChatRequest(BaseModel):
    version: Literal["1"] = "1"
    request_id: str = Field(min_length=1)
    conversation_id: str = Field(min_length=1)
    user: User
    history: list[HistoryMessage] = Field(default_factory=list, max_length=MAX_HISTORY)
    message: str = Field(max_length=MAX_TEXT)
    confirmed_action_id: str | None = Field(default=None, min_length=1)
    execution_context: ExecutionContext

    @model_validator(mode="after")
    def _message_matches_mode(self) -> "ChatRequest":
        if self.confirmed_action_id is None:
            if not self.message.strip():
                raise ValueError("message must be non-empty without confirmed_action_id")
        elif self.message != "":
            raise ValueError("message must be empty with confirmed_action_id")
        return self


class Action(BaseModel):
    id: str
    tool: Literal["execute_action"] = "execute_action"  # инструмент исполнения, не бизнес-операция
    kind: str  # бизнес-операция из реестра Go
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
