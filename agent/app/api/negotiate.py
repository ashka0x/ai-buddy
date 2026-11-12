"""Выбор формата ответа по Accept (specs/backend-agent-decisions.md §6)."""

JSON = "json"
SSE = "sse"

_MATCH = {
    JSON: {"application/json", "application/*", "*/*"},
    SSE: {"text/event-stream", "text/*", "*/*"},
}


def _q(params: list[str]) -> float:
    for p in params:
        key, _, value = p.strip().partition("=")
        if key.strip() == "q":
            try:
                return float(value)
            except ValueError:
                return 0.0
    return 1.0


def choose_format(accept: str | None) -> str | None:
    """JSON по умолчанию и при равных q; None — ни один формат не допустим (406)."""
    if accept is None or not accept.strip():
        return JSON
    best: dict[str, float] = {}
    for item in accept.split(","):
        media, *params = item.split(";")
        media = media.strip().lower()
        q = _q(params)
        for fmt, names in _MATCH.items():
            if media in names and q > 0:
                best[fmt] = max(best.get(fmt, 0.0), q)
    if not best:
        return None
    return JSON if best.get(JSON, 0.0) >= best.get(SSE, 0.0) else SSE
