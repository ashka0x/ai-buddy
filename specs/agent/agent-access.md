# Спецификация: доступ и приватность

Код: `agent/app/api/main.py`, `agent/app/schemas.py`, `agent/app/mcp_client/`, `agent/app/logging.py`.
Контракт: `../agent-api.yaml`, `../backend-agent-decisions.md` §2–3, §7.

## Цель
Гарантировать, что агент принимает запросы только от Go, работает от имени ровно одного
пользователя на обращение, не смешивает пользователей и не раскрывает секреты.

## Требования

**Служебная авторизация Go → Agent**
- AG-ACC-1. `POST /chat` требует `Authorization: Bearer <AGENT_SERVICE_TOKEN>`. Сравнение — `hmac.compare_digest`. Нет или неверный токен → 401 `unauthorized` с `WWW-Authenticate: Bearer`.
- AG-ACC-2. Если `AGENT_SERVICE_TOKEN` не задан, `/chat` закрыт: 503 `agent_unavailable` (fail-closed).
- AG-ACC-3. Авторизация проверяется раньше разбора тела: без секрета нельзя получить ни 422, ни 413.
- AG-ACC-4. `run_token` не принимается как служебный токен. `/health` не требует авторизации.

**Run-token и MCP**
- AG-ACC-5. На каждое обращение создаётся отдельный MCP-клиент; `run_token` передаётся в `Authorization` каждого MCP HTTP-запроса. Клиент закрывается после завершения, ошибки или отмены. Общего состояния и общего токена нет.
- AG-ACC-6. Два параллельных обращения разных пользователей не смешивают токены и результаты.
- AG-ACC-7. Адрес MCP берётся из `BACKEND_MCP_URL`, не из запроса и не от модели.
- AG-ACC-8. Модель не передаёт и не видит идентификатор пользователя: пользователь определяется Go по `run_token`. Ключи `user_id`, `team_id`, `owner_id` вырезаются из аргументов любых инструментов (рекурсивно) до вызова MCP и до построения карточки; в системном сообщении указана текущая дата (UTC), чтобы модель не угадывала год.

**Секреты**
- AG-ACC-9. `run_token` и служебный токен не попадают в промпт, историю, ответ (включая тексты ошибок 422), SSE и логи. В моделях токены имеют тип `SecretStr`; логи проходят через редактор Bearer/`run_token`.
- AG-ACC-10. Ответы об ошибках не содержат traceback и внутренних деталей.

**Валидация входа**
- AG-ACC-11. Запрос проверяется строго: `version == "1"`; `request_id`, `conversation_id`, `user.id` непусты; `user.role ∈ {intern, mentor, admin}`; `team_id` — непустая строка или `null`; `history` ≤ 20 элементов, роли только user/assistant; `message` и `content` ≤ 8000 символов; без `confirmed_action_id` `message` непуст после trim, с ним — ровно `""`.
- AG-ACC-12. Ошибки формата `ErrorResponse`: 400 `invalid_json`, 401, 406, 413 (тело > 1 MiB), 422 `invalid_request`, 500, 503. `request_id` берётся из тела, если читается, иначе `null`. В тексте 422 только путь поля и тип ошибки, без значений.
- AG-ACC-13. Дополнительные неизвестные поля запроса игнорируются; `attributes` не дают прав.

## Сценарии
1. *Вызов без секрета / с чужим* → 401, тело не разбирается.
2. *Сервис запущен без `AGENT_SERVICE_TOKEN`* → любой `/chat` даёт 503.
3. *Невалидный запрос с настоящим `run_token`* → 422 без токена в ответе.
4. *Два пользователя одновременно* → у каждого свой токен в MCP-вызовах, ответы не перемешаны.
5. *Токен в логах* → везде заменён на `***`.

## Критерии приёмки и тесты
| Требование | Тест |
|---|---|
| AG-ACC-1 | `test_chat_without_service_token_is_401`, `test_chat_with_wrong_service_token_is_401` |
| AG-ACC-2 | `test_unconfigured_service_token_fails_closed` |
| AG-ACC-3 | `test_auth_checked_before_validation` |
| AG-ACC-4 | `test_run_token_is_not_accepted_as_service_token`, `test_health_needs_no_auth` |
| AG-ACC-5 | `test_mcp_client.py::test_prepare_action_ok_and_token_recorded`, `test_bad_token_rejected` |
| AG-ACC-6 | `test_isolation.py::test_parallel_chats_never_mix_run_tokens` |
| AG-ACC-8 | `test_orchestrator.py::test_identity_keys_stripped_from_tool_args`, `test_prompts.py` |
| AG-ACC-9 | `test_422_never_echoes_run_token`, `test_run_token_is_hidden_in_repr_and_dump`, `test_logging.py::test_chat_does_not_leak_token_into_any_logs`, `test_redact_patterns` |
| AG-ACC-10 | `test_unhandled_error_is_500_without_details` |
| AG-ACC-11 | `test_strict_request_validation` (12 нарушений), `test_continuation_request_is_valid`, `test_unknown_version_rejected` |
| AG-ACC-12 | `test_invalid_body_is_422_error_response`, `test_invalid_json_is_400`, `test_oversized_body_is_413`, `test_error_responses_conform` |

## Пробелы
- Совместимость с реальным Go MCP (заголовок на каждый запрос, истёкший/отозванный токен) не проверена; в моке отзыв имитируется отсутствием токена в наборе.
- 413 определяется по `Content-Length`; тело без этого заголовка (chunked) по размеру не ограничивается.
- Нет ограничения частоты запросов: считаем, что его обеспечивает Go.
- Запись `AGENT_SERVICE_TOKEN` в `.env` — ответственность оператора; в репо только `.env.example`.
