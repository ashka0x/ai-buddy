from datetime import date, datetime, timedelta, timezone

from app.prompts.loader import build_system_message, system_prompt
from app.schemas import User


def test_system_message_has_today_and_user_context():
    msg = build_system_message(User(id="u-1", role="intern", team_id="t-3"), None, date(2026, 11, 13))
    assert "Сегодня: 2026-11-13" in msg and "роль — intern" in msg and "t-3" in msg


def test_today_defaults_to_current_date():
    msg = build_system_message(User(id="u-1", role="intern", team_id=None), None)
    assert f"Сегодня: {datetime.now(timezone(timedelta(hours=3))).date().isoformat()}" in msg


def test_prompt_forbids_identity_args():
    assert "user_id" in system_prompt()


def test_prompt_forbids_technical_ids_in_replies():
    prompt = system_prompt()
    assert "технические идентификаторы" in prompt and "action_id" in prompt
