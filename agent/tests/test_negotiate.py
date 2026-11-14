import pytest

from app.api.negotiate import JSON, SSE, choose_format


@pytest.mark.parametrize(
    "accept,expected",
    [
        (None, JSON),
        ("", JSON),
        ("application/json", JSON),
        ("*/*", JSON),
        ("text/event-stream", SSE),
        ("text/event-stream, application/json", JSON),  # равные q -> JSON
        ("text/event-stream;q=0.9, application/json;q=0.5", SSE),
        ("application/json;q=0, text/event-stream", SSE),
        ("text/event-stream;q=abc, application/json;q=0.1", JSON),
        ("text/html", None),
        ("text/event-stream;q=0", None),
    ],
)
def test_choose_format(accept, expected):
    assert choose_format(accept) == expected
