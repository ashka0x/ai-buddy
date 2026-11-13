from datetime import UTC, date, datetime
from functools import lru_cache
from pathlib import Path

from app.schemas import User

_DIR = Path(__file__).parent


@lru_cache
def system_prompt() -> str:
    return (_DIR / "system.md").read_text(encoding="utf-8")


def build_system_message(
    user: User, confirmed_action_id: str | None, today: date | None = None
) -> str:
    today = today or datetime.now(UTC).date()
    parts = [
        system_prompt().strip(),
        f"Сегодня: {today.isoformat()}. Даты без года бери ближайшие будущие.",
        f"Пользователь: роль — {user.role}.",
    ]
    if user.team_id:
        parts.append(f"Команда пользователя: {user.team_id}.")
    if confirmed_action_id:
        parts.append(
            f"Пользователь подтвердил действие {confirmed_action_id}. "
            "Исполни его инструментом execute_action и сообщи результат."
        )
    return "\n".join(parts)
