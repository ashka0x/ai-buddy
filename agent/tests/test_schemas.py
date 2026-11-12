import pytest
from pydantic import ValidationError

from app.schemas import ChatRequest, ChatResponse

REQUEST = {
    "version": "1",
    "request_id": "r-101",
    "conversation_id": "c-42",
    "user": {"id": "u-17", "role": "intern", "team_id": "t-3"},
    "history": [],
    "message": "Помоги запросить доступ",
    "confirmed_action_id": None,
    "execution_context": {"run_token": "secret-token"},
}


def test_request_parses_contract_example():
    req = ChatRequest.model_validate(REQUEST)
    assert req.user.role == "intern"
    assert req.execution_context.run_token.get_secret_value() == "secret-token"


def test_run_token_is_hidden_in_repr_and_dump():
    req = ChatRequest.model_validate(REQUEST)
    assert "secret-token" not in repr(req)
    assert "secret-token" not in req.model_dump_json()


def test_request_requires_execution_context():
    bad = {k: v for k, v in REQUEST.items() if k != "execution_context"}
    with pytest.raises(ValidationError):
        ChatRequest.model_validate(bad)


def test_unknown_version_rejected():
    with pytest.raises(ValidationError):
        ChatRequest.model_validate({**REQUEST, "version": "2"})


def test_response_defaults():
    resp = ChatResponse(request_id="r-1", reply="ok")
    assert resp.actions == [] and resp.sources == [] and resp.error is None
