"""Ответы агента проверяются по схемам specs/agent-api.yaml (источник истины — backend)."""

from pathlib import Path

import pytest
import yaml
from jsonschema import Draft202012Validator

from app.api.main import get_llm
from app.llm.fake import FakeLLM
from tests.conftest import chat_body
from tests.test_sse_and_rag_flow import SSE_HEADERS, _sse_events

SPEC = yaml.safe_load(
    (Path(__file__).parents[2] / "specs" / "agent-api.yaml").read_text(encoding="utf-8")
)
SCHEMAS = SPEC["components"]["schemas"]


def _to_json_schema(node):
    """OpenAPI 3.0 -> JSON Schema: nullable и ссылки на components."""
    if isinstance(node, list):
        return [_to_json_schema(n) for n in node]
    if not isinstance(node, dict):
        return node
    out = {}
    for key, value in node.items():
        if key == "$ref":
            out[key] = value.replace("#/components/schemas/", "#/$defs/")
        elif key in ("nullable", "writeOnly", "example", "format"):
            continue
        else:
            out[key] = _to_json_schema(value)
    if node.get("nullable"):
        out = {"anyOf": [out, {"type": "null"}]}
    return out


def validator(name: str) -> Draft202012Validator:
    schema = {"$ref": f"#/$defs/{name}", "$defs": _to_json_schema(SCHEMAS)}
    return Draft202012Validator(schema)


def test_request_example_from_spec_is_accepted_by_our_model():
    from app.schemas import ChatRequest

    examples = SPEC["paths"]["/chat"]["post"]["requestBody"]["content"]["application/json"][
        "examples"
    ]
    for ex in examples.values():
        ChatRequest.model_validate(ex["value"])


def test_our_request_fixture_conforms_to_spec():
    body = chat_body()
    body.update(
        version="1",
        history=[],
        confirmed_action_id=None,
        user={**body["user"], "attributes": {}},
    )
    errors = list(validator("ChatRequest").iter_errors(body))
    assert errors == []


@pytest.mark.parametrize("scenario", ["draft", "text", "failure"])
def test_json_response_conforms(make_client, scenario):
    overrides = {}
    if scenario == "text":
        overrides = {get_llm: lambda: FakeLLM([FakeLLM.text("Привет")])}
    if scenario == "failure":
        overrides = {get_llm: lambda: FakeLLM([RuntimeError("x")])}
    resp = make_client(overrides).post("/chat", json=chat_body())
    assert list(validator("ChatResponse").iter_errors(resp.json())) == []


def test_error_responses_conform(make_client):
    client = make_client()
    for resp in (
        client.post("/chat", json={"message": "x"}),
        client.post("/chat", content=b"{", headers={"Content-Type": "application/json"}),
        client.post("/chat", json=chat_body(), headers={"Authorization": "Bearer nope"}),
        client.post("/chat", json=chat_body(), headers={"Accept": "text/html"}),
    ):
        assert resp.status_code in (400, 401, 406, 422)
        assert list(validator("ErrorResponse").iter_errors(resp.json())) == []


def test_sse_events_conform(make_client):
    resp = make_client().post("/chat", json=chat_body(), headers=SSE_HEADERS)
    schema_for = {"status": "StatusEvent", "action": "ActionEvent", "final": "ChatResponse"}
    for event, data in _sse_events(resp.text):
        assert list(validator(schema_for[event]).iter_errors(data)) == [], event
