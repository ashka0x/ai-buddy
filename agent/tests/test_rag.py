import pytest

from app.rag.index import Chunk, KnowledgeBase, is_allowed, to_source
from app.schemas import User


def user(role="intern", uid="u-1", team="t-3") -> User:
    return User(id=uid, role=role, team_id=team)


def chunk(**over) -> Chunk:
    base = {
        "id": "d#chunk-001",
        "title": "T",
        "url": None,
        "text": "отгул оформляется заявкой",
        "allowed_roles": ("intern",),
        "visibility": "company",
        "team_id": None,
        "owner_id": None,
        "is_test_data": True,
    }
    return Chunk(**{**base, **over})


@pytest.mark.parametrize(
    "u,c,expected",
    [
        (user(), chunk(), True),
        (user("mentor"), chunk(), False),  # роль не в allowed_roles
        (user("admin"), chunk(), False),  # admin без обхода ACL
        (user(), chunk(visibility="team", team_id="t-3"), True),
        (user(), chunk(visibility="team", team_id="t-9"), False),
        (user(team=None), chunk(visibility="team", team_id="t-3"), False),
        (user(), chunk(visibility="private", owner_id="u-1"), True),
        (user(), chunk(visibility="private", owner_id="u-2"), False),
        (user(), chunk(allowed_roles=()), False),  # нет ACL
        (user(), chunk(allowed_roles=("hacker",)), False),  # некорректный ACL
        (user(), chunk(visibility="secret"), False),
        (user(), chunk(visibility="team", team_id=None), False),
        (user(), chunk(visibility="private", owner_id=None), False),
    ],
)
def test_is_allowed(u, c, expected):
    assert is_allowed(u, c) is expected


def test_search_filters_before_ranking():
    kb = KnowledgeBase(
        [
            chunk(id="a#1", visibility="team", team_id="t-9", text="отгул отгул отгул секрет"),
            chunk(id="b#1", text="отгул оформляется заявкой"),
        ]
    )
    assert [c.id for c in kb.search(user(), "как оформить отгул")] == ["b#1"]


def test_invalid_acl_not_indexed_and_no_match_is_empty():
    kb = KnowledgeBase([chunk(allowed_roles=())])
    assert kb.search(user(), "отгул") == []
    assert KnowledgeBase([chunk()]).search(user(), "погода на марсе") == []


def test_builtin_docs_respect_roles_and_teams():
    kb = KnowledgeBase.from_file()

    def ids(u, q):
        return {c.id for c in kb.search(u, q)}

    assert any(i.startswith("doc-onboarding#chunk-") for i in ids(user(), "оформить отгул"))
    assert ids(user(), "еженедельная") == set()  # руководство — для mentor
    assert ids(user("mentor"), "еженедельная") != set()
    assert ids(user(team="t-3"), "стендап ретроспектива") != set()
    assert ids(user(team="t-7"), "стендап ретроспектива") == set()


def test_source_snippet_is_truncated_and_marked_test_data():
    src = to_source(chunk(text="а" * 1000))
    assert len(src.snippet) <= 301 and src.is_test_data and src.id == "d#chunk-001"
    assert to_source(chunk(text="коротко")).snippet == "коротко"


def test_checklist_loaded_and_answers_intern_questions():
    kb = KnowledgeBase.from_file()
    top = kb.search(user(), "как настроить avito-cli", k=1)
    assert top and top[0].id.startswith("checklist-backend#") and "avito-cli" in top[0].text
    assert top[0].is_test_data and "не регламент Авито" in top[0].text
    assert any("Защита данных" in c.text for c in kb.search(user(), "защита персональных данных"))


def test_checklist_mentor_tasks_hidden_from_intern():
    kb = KnowledgeBase.from_file()
    q = "проверь презентацию стажёра бриф для бадди"
    assert not any(c.id.startswith("checklist-mentor#") for c in kb.search(user(), q, k=50))
    assert any(c.id.startswith("checklist-mentor#") for c in kb.search(user("mentor"), q))


def test_from_file_single_path(tmp_path):
    f = tmp_path / "d.json"
    f.write_text(
        '[{"id":"x","title":"T","allowed_roles":["intern"],"visibility":"company","chunks":["отгул тест"]}]',
        encoding="utf-8",
    )
    assert [c.id for c in KnowledgeBase.from_file(f).search(user(), "отгул")] == ["x#chunk-001"]


def test_corpus_wide_token_does_not_match_alone():
    # «стажёр» есть в каждом фрагменте: сам по себе он не должен давать совпадение (AG-RAG-12)
    chunks = [chunk(id=f"d#chunk-{n:03d}", text=f"стажёр тема{n}") for n in range(1, 11)]
    kb = KnowledgeBase(chunks)
    assert kb.search(user(), "стажёр") == []
    assert [c.id for c in kb.search(user(), "стажёр тема3")] == ["d#chunk-003"]


def test_small_corpus_keeps_all_tokens():
    kb = KnowledgeBase([chunk(text="стажёр отгул")])
    assert len(kb.search(user(), "стажёр")) == 1


def test_bm25_prefers_rarer_term_and_denser_match():
    chunks = [
        chunk(id="d#chunk-001", text="отгул отпуск график работы команды"),
        chunk(id="d#chunk-002", text="отгул оформляется заявкой руководителю заявкой"),
        chunk(id="d#chunk-003", text="график встреч команды"),
    ]
    kb = KnowledgeBase(chunks)
    # «заявк» редкое слово и встречается дважды -> выше, чем фрагмент с частым «график»
    assert kb.search(user(), "заявка на отгул")[0].id == "d#chunk-002"
    # при равном вхождении короче фрагмент — выше (нормировка на длину)
    assert [c.id for c in kb.search(user(), "график")] == ["d#chunk-003", "d#chunk-001"]


def test_title_match_outweighs_body_match():
    chunks = [
        chunk(id="d#chunk-001", title="Доступы", text="как получить нужные права в системе"),
        chunk(id="d#chunk-002", title="Общее", text="доступы выдаёт наставник"),
    ]
    assert KnowledgeBase(chunks).search(user(), "доступы")[0].id == "d#chunk-001"


def test_forbidden_chunks_do_not_change_ranking_or_stopwords():
    """AG-RAG-5: статистика BM25 и стоп-слова считаются только по разрешённым фрагментам."""
    visible = [chunk(id=f"v#chunk-{n:03d}", text=f"тема{n} слово") for n in range(1, 11)]
    # В закрытых фрагментах «тема3» встречается везде: по всему корпусу она стала бы «общей»
    hidden = [
        chunk(id=f"h#chunk-{n:03d}", text="тема3 секрет", allowed_roles=("mentor",))
        for n in range(1, 30)
    ]
    only_visible = KnowledgeBase(visible).search(user(), "тема3")
    with_hidden = KnowledgeBase(visible + hidden).search(user(), "тема3")
    assert [c.id for c in only_visible] == [c.id for c in with_hidden] == ["v#chunk-003"]


def test_search_with_nothing_allowed_is_empty_and_stats_are_cached():
    kb = KnowledgeBase([chunk(allowed_roles=("mentor",))])
    assert kb.search(user("intern"), "отгул") == []
    kb2 = KnowledgeBase([chunk()])
    kb2.search(user(), "отгул")
    kb2.search(user(), "заявка")
    assert len(kb2._stats_cache) == 1  # одинаковый набор разрешённых фрагментов -> одна статистика
