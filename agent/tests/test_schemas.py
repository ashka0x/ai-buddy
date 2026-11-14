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


@pytest.mark.parametrize("status", ["running", "unknown"])
def test_action_accepts_contract_statuses(status):
    from app.schemas import Action

    assert Action(id="a", kind="k", status=status).status == status


def test_response_rejects_empty_reply():
    with pytest.raises(ValidationError):
        ChatResponse(request_id="r-1", reply="")


def _bad(**over):
    return {**REQUEST, **over}


@pytest.mark.parametrize(
    "payload",
    [
        _bad(user={"id": "u", "role": "superuser", "team_id": None}),
        _bad(user={"id": "", "role": "intern"}),
        _bad(user={"id": "u", "role": "intern", "team_id": ""}),
        _bad(message="x" * 8001),
        _bad(history=[{"role": "user", "content": "x"}] * 21),
        _bad(history=[{"role": "system", "content": "x"}]),
        _bad(history=[{"role": "user", "content": "x" * 8001}]),
        _bad(message="   "),
        _bad(message="текст", confirmed_action_id="a-1"),
        _bad(message=" ", confirmed_action_id="a-1"),
        _bad(message="", confirmed_action_id=""),
        _bad(request_id=""),
    ],
)
def test_strict_request_validation(payload):
    with pytest.raises(ValidationError):
        ChatRequest.model_validate(payload)


def test_continuation_request_is_valid():
    req = ChatRequest.model_validate(_bad(message="", confirmed_action_id="a-1"))
    assert req.confirmed_action_id == "a-1"
