# Спецификация: агентный цикл

Код: `agent/app/orchestrator/loop.py`, `agent/app/api/main.py`, `agent/app/llm/`.

## Цель
Обработать одно обращение стажёра: понять запрос, при необходимости обратиться к инструментам
и базе знаний, вернуть понятный ответ, карточки действий и источники — укладываясь в бюджеты и
не ломаясь при сбоях LLM или backend.

## Требования

**Шаги**
- AG-LOOP-1. Цикл: запрос к LLM (system + история + сообщение + описания инструментов) → если LLM просит инструменты, выполнить их и вернуть результаты в LLM → иначе вернуть её текст как ответ.
- AG-LOOP-2. Модель только выбирает инструмент и аргументы. Выполнение и права — за Go (MCP). Имя инструмента, которого нет в `tools/list` (и нет локального `search_knowledge`), в backend не отправляется; модель получает `unknown_tool`.
- AG-LOOP-3. Результат инструмента, включая отказ, возвращается модели как tool-сообщение; модель объясняет отказ пользователю своими словами и не обходит его (system-промпт).
- AG-LOOP-4. Продолжение после подтверждения (`message == ""`) не добавляет пустой user-ход в LLM.
- AG-LOOP-5. System-сообщение содержит роль и команду пользователя и, при продолжении, `confirmed_action_id`. Оно **не** содержит `run_token` и служебный токен.

**Бюджеты (по умолчанию из `backend-agent-decisions.md` §7)**
- AG-LOOP-6. Не более 5 вызовов LLM на обращение → иначе `step_limit`.
- AG-LOOP-7. Не более 8 MCP `tools/call` → иначе `step_limit`. Локальный поиск не расходует этот лимит.
- AG-LOOP-8. Общий бюджет 120 с; один вызов LLM ≤ 30 с, один MCP-вызов ≤ 10 с, оба ограничены остатком бюджета. Исчерпание бюджета → `run_timeout`; таймаут LLM при свободном бюджете → `llm_timeout`.
- AG-LOOP-9. Автоматических повторов LLM/MCP нет.

**Ошибки (контролируемые, HTTP 200)**

| code | Когда | retryable |
|---|---|---|
| `llm_timeout` | LLM не ответила за свой таймаут | true |
| `llm_unavailable` | любое исключение провайдера | true |
| `tool_error` | MCP недоступен при подключении или `tools/list` | false |
| `tool_outcome_unknown` | исход `execute_action` неизвестен (см. agent-actions) | false |
| `run_timeout` | исчерпан общий бюджет | false |
| `step_limit` | превышен лимит LLM- или MCP-вызовов | false |

- AG-LOOP-10. При контролируемом сбое ответ содержит понятный `reply`, а также уже известные `actions` и `sources` (они не теряются).
- AG-LOOP-11. `reply` и `error.message` непусты. Пустой ответ модели заменяется фиксированным текстом.
- AG-LOOP-12. Необработанное исключение вне цикла → HTTP 500 `internal_error` (или событие `error` в SSE) без traceback и деталей.
- AG-LOOP-13. Не настроен LLM-провайдер → HTTP 503 `agent_unavailable`, retryable=true.

**Транспорт ответа**
- AG-LOOP-14. `Accept: application/json` или его отсутствие → итоговый JSON. `text/event-stream` → SSE: `status(accepted)`, затем `status(thinking | retrieving | calling_tool)` и `action` по ходу, ровно одно `final` (в том числе с `error`) либо `error` при непредвиденном сбое. Каждые 15 с без событий — `: ping`.
- AG-LOOP-15. При равных `q` выбирается JSON; ни один формат не допустим → 406.
- AG-LOOP-16. При обрыве соединения (SSE и JSON) цикл отменяется и MCP-клиент закрывается. Отмена не откатывает операции, уже выполненные Go.
- AG-LOOP-18. System-промпт требует не называть пользователю технические идентификаторы (action_id, id фрагментов, имена инструментов): карточку и источники показывает интерфейс. Поведение модели проверяется оценочным прогоном (`scripts/eval_scenarios.py`, критерий «нет `act-` в ответе»).
- AG-LOOP-17. Состояние диалога между обращениями не хранится: историю присылает Go.

## Сценарии
1. *Обычный вопрос.* LLM отвечает текстом без инструментов → `reply`, `actions: []`, `error: null`.
2. *Вопрос по базе знаний.* LLM вызывает `search_knowledge` → фрагменты (только разрешённые) → ответ; `sources` заполнены (agent-rag).
3. *Отказ backend.* `prepare_action` вернул `permission_denied` (`isError=true`, `action = null`) → модель получает отказ и объясняет его; `error` пусто (отказ — не сбой агента).
4. *Зависла LLM.* Вызов превысил 30 с → `llm_timeout`, `retryable: true`, `reply` с просьбой повторить.
5. *Бесконечные вызовы инструментов.* После 5-го вызова LLM или 8-го MCP → `step_limit`, известные карточки сохранены.
6. *MCP недоступен.* Не удалось подключиться или получить `tools/list` → `tool_error`, `actions: []`.

## Критерии приёмки и тесты
| Требование | Тест |
|---|---|
| AG-LOOP-1, 3 | `test_orchestrator.py::test_plain_text_answer`, `test_permission_denied_is_explained_without_card` |
| AG-LOOP-18 | `test_prompts.py::test_prompt_forbids_technical_ids_in_replies`, `scripts/eval_scenarios.py` |
| AG-LOOP-2 | `test_unknown_tool_not_sent_to_backend` |
| AG-LOOP-4 | `test_continuation_sends_no_empty_user_turn` |
| AG-LOOP-5 | `test_token_never_reaches_llm_and_context_is_passed` |
| AG-LOOP-6 | `test_iteration_limit_keeps_actions` |
| AG-LOOP-7 | `test_mcp_call_limit` |
| AG-LOOP-8 | `test_llm_timeout`, `test_budget_exceeded`, `test_mcp_timeout_is_capped_by_remaining_budget`, `test_budget_spent_before_mcp_call` |
| AG-LOOP-10 | `test_search_knowledge_bad_query_and_sources_kept_on_failure`, `test_iteration_limit_keeps_actions` |
| AG-LOOP-11 | `test_empty_model_reply_gets_fallback`, `test_response_rejects_empty_reply` |
| AG-LOOP-12 | `test_api_chat.py::test_unhandled_error_is_500_without_details`, `test_sse_unexpected_failure_is_error_event` |
| AG-LOOP-13 | `test_unconfigured_llm_provider_is_503` |
| AG-LOOP-14 | `test_sse_status_action_final`, `test_sse_heartbeat_ping`, `test_sse_controlled_failure_is_final_with_error`, `test_sse_events_conform` |
| AG-LOOP-15 | `test_negotiate.py::test_choose_format`, `test_not_acceptable_is_406_json`, `test_json_when_both_accepted_equally` |
| AG-LOOP-6..13, сбои LLM/MCP | `test_llm_unexpected_exception_not_retryable`, `test_llm_provider_error_retryable`, `test_list_tools_failure_is_controlled_error`, `test_bad_token_gives_controlled_tool_error`, `test_unreachable_backend_gives_controlled_error` |

## Пробелы
- AG-LOOP-16: проверен для обоих режимов: `test_json_mode_cancels_loop_when_client_disconnects` и `test_sse_mode_cancels_loop_when_client_disconnects` (реальный сервер, «зависшая» модель, обрыв клиента, MCP-клиент закрыт). Обрыв в JSON-режиме обнаруживается опросом раз в 0,5 с (`DISCONNECT_POLL_S`); служебная авторизация — чистый ASGI-middleware (BaseHTTPMiddleware ломает `is_disconnected()`).
- Качество ответов реальной LLM не измеряется: тесты идут на `FakeLLM`. Набор вопросов стажёра (`agent/tests/fixtures/questions.yaml`) ещё не составлен.
