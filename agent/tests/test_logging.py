import io
import logging

from app.api.main import get_llm
from app.llm.fake import FakeLLM
from app.logging import RedactFilter, redact, setup_logging
from tests.conftest import TOKEN_A, chat_body


def test_redact_patterns():
    assert "abc123" not in redact("Authorization: Bearer abc123")
    assert "abc123" not in redact("{'run_token': 'abc123', 'x': 1}")
    assert "abc123" not in redact('run_token="abc123"')
    assert redact("обычная строка") == "обычная строка"


def test_filter_redacts_formatted_args():
    stream = io.StringIO()
    handler = logging.StreamHandler(stream)
    handler.addFilter(RedactFilter())
    logger = logging.getLogger("t.redact")
    logger.addHandler(handler)
    logger.warning("header %s", "Bearer SECRET")
    assert "SECRET" not in stream.getvalue() and "Bearer ***" in stream.getvalue()


def test_setup_logging_is_idempotent():
    setup_logging()
    setup_logging()
    for h in logging.getLogger().handlers:
        assert sum(isinstance(f, RedactFilter) for f in h.filters) <= 1


def test_chat_does_not_leak_token_into_any_logs(make_client, caplog):
    caplog.set_level(logging.DEBUG)
    llm = lambda: FakeLLM(
        [
            RuntimeError("fail"),
        ]
    )
    make_client({get_llm: llm}).post("/chat", json=chat_body())
    make_client().post("/chat", json=chat_body())
    assert TOKEN_A not in caplog.text
