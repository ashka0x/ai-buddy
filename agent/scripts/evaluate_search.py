"""Сравнение BM25 с подсчётом совпавших слов на вопросах проекта.

Запуск из agent/: uv run python scripts/evaluate_search.py
Оба варианта применяют одинаковые права и возвращают до 3 фрагментов.
"""

import json
import re
import sys
from pathlib import Path

import yaml

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.rag.index import KnowledgeBase, is_allowed
from app.schemas import User


def words(text: str) -> set[str]:
    return {word for word in re.findall(r"\w+", text.lower()) if len(word) > 2}


def word_overlap(kb, user, query):
    terms = words(query)
    scores = [
        (len(terms & words(chunk.title + " " + chunk.text)), chunk)
        for chunk, _ in kb._chunks
        if is_allowed(user, chunk)
    ]
    scores.sort(key=lambda item: -item[0])
    return [chunk for score, chunk in scores[:3] if score > 0]


def evaluate(kb, cases, search):
    result = {
        "source_hits_at_3": {"passed": 0, "total": 0},
        "empty_results": {"passed": 0, "total": 0},
        "access_checks": {"passed": 0, "total": 0},
        "failed_cases": [],
    }
    for case in cases:
        user = User(id="u-1", role=case["role"], team_id=case.get("team_id", "t-3"))
        ids = [chunk.id for chunk in search(kb, user, case["question"])]
        checks = []
        if "expect_any" in case:
            checks.append(("source_hits_at_3", bool(set(ids) & set(case["expect_any"]))))
        if case.get("expect_empty"):
            checks.append(("empty_results", not ids))
        if case.get("forbid"):
            checks.append(
                (
                    "access_checks",
                    not any(i.startswith(prefix) for i in ids for prefix in case["forbid"]),
                )
            )
        for name, passed in checks:
            result[name]["total"] += 1
            result[name]["passed"] += int(passed)
        if not all(passed for _, passed in checks):
            result["failed_cases"].append({"id": case["id"], "found": ids})
    return result


def main():
    fixture = Path(__file__).resolve().parents[1] / "tests/fixtures/questions.yaml"
    cases = yaml.safe_load(fixture.read_text(encoding="utf-8"))["questions"]
    kb = KnowledgeBase.from_file()
    report = {
        "dataset": "tests/fixtures/questions.yaml",
        "questions": len(cases),
        "word_overlap": evaluate(kb, cases, word_overlap),
        "bm25": evaluate(kb, cases, lambda index, user, query: index.search(user, query)),
    }
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
