"""Набор вопросов стажёра (tests/fixtures/questions.yaml) против поиска с ACL."""

from pathlib import Path

import pytest
import yaml

from app.rag.index import KnowledgeBase
from app.schemas import User

CASES = yaml.safe_load((Path(__file__).parent / "fixtures" / "questions.yaml").read_text("utf-8"))["questions"]


def _param(case: dict):
    marks = [pytest.mark.xfail(strict=True, reason=case["known_gap"])] if case.get("known_gap") else []
    return pytest.param(case, id=case["id"], marks=marks)


@pytest.fixture(scope="module")
def kb() -> KnowledgeBase:
    return KnowledgeBase.from_file()


@pytest.mark.parametrize("case", [_param(c) for c in CASES])
def test_question_retrieval(kb, case):
    user = User(id="u-1", role=case["role"], team_id=case.get("team_id", "t-3"))
    found = [c.id for c in kb.search(user, case["question"])]
    if case.get("expect_empty"):
        assert found == []
    if "expect_any" in case:
        assert set(found) & set(case["expect_any"]), f"{case['question']!r} -> {found}"
    for prefix in case.get("forbid", []):
        assert not any(i.startswith(prefix) for i in found), f"{prefix} в выдаче: {found}"


def test_question_set_is_well_formed():
    ids = [c["id"] for c in CASES]
    assert len(ids) == len(set(ids)) >= 15
    assert all(c["role"] in {"intern", "mentor", "admin"} for c in CASES)
    assert all(("expect_any" in c) or c.get("forbid") or c.get("expect_empty") for c in CASES)
