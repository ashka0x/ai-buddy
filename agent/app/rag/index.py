"""Поиск по базе знаний с ACL (specs/backend-agent-decisions.md §4).

Фильтр по правам применяется ДО ранжирования и до передачи текста модели.
Документ с отсутствующим или некорректным ACL в поиск не попадает.
"""

import json
import math
import re
from collections import Counter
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
MIN_CORPUS_FOR_COMMON = 10
TITLE_BOOST = 2  # во сколько раз заголовок весит больше текста
BM25_K1, BM25_B = 1.5, 0.75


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


def _tokens(text: str) -> list[str]:
    # Грубая нормализация окончаний: префикс 5 символов — достаточно для прототипа.
    return [w[:5] for w in re.findall(r"\w+", text.lower()) if len(w) > 2]


@dataclass(frozen=True)
class _Stats:
    """Статистика корпуса для BM25 — только по фрагментам, доступным пользователю."""

    n: int
    avgdl: float
    df: dict[str, int]
    common: frozenset[str]


class KnowledgeBase:
    def __init__(self, chunks: list[Chunk]):
        # Заголовок весит вдвое больше текста: совпадение с названием документа важнее.
        self._chunks = [
            (c, Counter(_tokens(c.text) + _tokens(c.title) * TITLE_BOOST))
            for c in chunks
            if _acl_valid(c)
        ]
        self._stats_cache: dict[tuple[str, ...], _Stats] = {}

    def _stats(self, allowed: list[tuple[Chunk, Counter[str]]]) -> _Stats:
        """Статистика по разрешённым фрагментам: закрытые документы не влияют на выдачу (AG-RAG-5)."""
        key = tuple(c.id for c, _ in allowed)
        cached = self._stats_cache.get(key)
        if cached is not None:
            return cached
        df: Counter[str] = Counter()
        for _, tf in allowed:
            df.update(tf.keys())
        n = len(allowed)
        avgdl = sum(sum(tf.values()) for _, tf in allowed) / n if n else 0.0
        # Для малых корпусов (< 10 фрагментов) стоп-слов нет: доля там ничего не значит.
        common = (
            frozenset(t for t, k in df.items() if k > COMMON_TOKEN_SHARE * n)
            if n >= MIN_CORPUS_FOR_COMMON
            else frozenset()
        )
        stats = _Stats(n=n, avgdl=avgdl, df=dict(df), common=common)
        self._stats_cache[key] = stats
        return stats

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
        """BM25 по разрешённым фрагментам. Права применяются до статистики и ранжирования."""
        allowed = [(c, tf) for c, tf in self._chunks if is_allowed(user, c)]
        if not allowed:
            return []
        st = self._stats(allowed)
        terms = set(_tokens(query)) - st.common
        scored = []
        for chunk, tf in allowed:
            dl = sum(tf.values())
            score = 0.0
            for t in terms:
                f = tf.get(t, 0)
                if not f:
                    continue
                idf = math.log(1 + (st.n - st.df[t] + 0.5) / (st.df[t] + 0.5))
                score += (
                    idf * f * (BM25_K1 + 1) / (f + BM25_K1 * (1 - BM25_B + BM25_B * dl / st.avgdl))
                )
            if score > 0:
                scored.append((score, chunk))
        scored.sort(key=lambda s: -s[0])  # сортировка устойчива: при равенстве порядок корпуса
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
