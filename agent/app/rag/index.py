"""Поиск по базе знаний с ACL (specs/backend-agent-decisions.md §4).

Фильтр по правам применяется ДО ранжирования и до передачи текста модели.
Документ с отсутствующим или некорректным ACL в поиск не попадает.
"""

import json
import re
from dataclasses import dataclass
from pathlib import Path

from app.schemas import Source, User

ROLES = {"intern", "mentor", "admin"}
VISIBILITIES = {"company", "team", "private"}
DATA_DIR = Path(__file__).parent / "data"
SNIPPET_LEN = 300
# Токен, встречающийся в большей доле фрагментов, — «стоп-слово корпуса» («стажёр» в шапке
# каждого пункта чек-листа): по нему нельзя отличить релевантный фрагмент от случайного.
COMMON_TOKEN_SHARE = 0.3


@dataclass(frozen=True)
class Chunk:
    id: str  # document_id#chunk_id
    title: str
    url: str | None
    text: str
    allowed_roles: tuple[str, ...]
    visibility: str
    team_id: str | None
    owner_id: str | None
    is_test_data: bool


def _acl_valid(c: Chunk) -> bool:
    if not c.allowed_roles or not set(c.allowed_roles) <= ROLES:
        return False
    if c.visibility == "team":
        return bool(c.team_id)
    if c.visibility == "private":
        return bool(c.owner_id)
    return c.visibility == "company"


def is_allowed(user: User, chunk: Chunk) -> bool:
    """role ∈ allowed_roles И условие видимости; admin обхода не имеет."""
    if not _acl_valid(chunk) or user.role not in chunk.allowed_roles:
        return False
    if chunk.visibility == "team":
        return user.team_id is not None and user.team_id == chunk.team_id
    if chunk.visibility == "private":
        return user.id == chunk.owner_id
    return True


def _tokens(text: str) -> set[str]:
    # Грубая нормализация окончаний: префикс 5 символов — достаточно для прототипа.
    return {w[:5] for w in re.findall(r"\w+", text.lower()) if len(w) > 2}


class KnowledgeBase:
    def __init__(self, chunks: list[Chunk]):
        self._chunks = [(c, _tokens(c.title + " " + c.text)) for c in chunks if _acl_valid(c)]
        df: dict[str, int] = {}
        for _, toks in self._chunks:
            for t in toks:
                df[t] = df.get(t, 0) + 1
        limit = COMMON_TOKEN_SHARE * len(self._chunks)
        # Для малых корпусов (< 10 фрагментов) стоп-слов нет: доля там ничего не значит.
        self._common = {t for t, n in df.items() if n > limit} if len(self._chunks) >= 10 else set()

    @classmethod
    def from_file(cls, path: Path | None = None) -> "KnowledgeBase":
        """Один файл или (по умолчанию) все *.json из app/rag/data."""
        paths = [path] if path else sorted(DATA_DIR.glob("*.json"))
        docs = [d for p in paths for d in json.loads(p.read_text(encoding="utf-8"))]
        chunks: list[Chunk] = []
        for doc in docs:
            for n, text in enumerate(doc.get("chunks", []), start=1):
                chunks.append(
                    Chunk(
                        id=f"{doc['id']}#chunk-{n:03d}",
                        title=doc["title"],
                        url=doc.get("url"),
                        text=text,
                        allowed_roles=tuple(doc.get("allowed_roles") or ()),
                        visibility=doc.get("visibility", ""),
                        team_id=doc.get("team_id"),
                        owner_id=doc.get("owner_id"),
                        is_test_data=doc.get("is_test_data", True),
                    )
                )
        return cls(chunks)

    def search(self, user: User, query: str, k: int = 3) -> list[Chunk]:
        q = _tokens(query) - self._common
        scored = []
        for chunk, toks in self._chunks:
            if not is_allowed(user, chunk):
                continue
            score = len(q & toks)
            if score:
                scored.append((score, chunk))
        scored.sort(key=lambda s: -s[0])
        return [c for _, c in scored[:k]]


def to_source(chunk: Chunk) -> Source:
    snippet = chunk.text if len(chunk.text) <= SNIPPET_LEN else chunk.text[:SNIPPET_LEN] + "…"
    return Source(
        id=chunk.id,
        title=chunk.title,
        url=chunk.url,
        snippet=snippet,
        is_test_data=chunk.is_test_data,
    )
