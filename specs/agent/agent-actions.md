# Спецификация: действия с последствиями

Код: `agent/app/orchestrator/loop.py` (`_to_action`, политика `execute_action`), `agent/app/schemas.py`.
Контракт потока: `../backend-agent-decisions.md` §5.

## Цель
Выполнять действия (например, оформление отгула) безопасно: агент готовит черновик, пользователь
подтверждает его в интерфейсе, исполняет и сохраняет результат Go. Агент не может ни подтвердить,
ни изменить действие, ни выдумать его идентификатор.

## Поток
1. Обращение с сообщением: модель вызывает `prepare_action(kind, args)`. Go проверяет `kind`, `args`, права, сохраняет неизменяемый черновик и возвращает `action_id`, `status = needs_confirmation`.
2. Агент возвращает карточку. Пользователь подтверждает в Go (агент в этом не участвует).
3. Go присылает новое обращение с `confirmed_action_id`, `message == ""`.
4. Модель вызывает `execute_action(action_id)`; Go проверяет токен, подтверждение, права и исполняет.
5. Агент возвращает карточку с фактическим статусом и текст.

## Требования

**Карточки**
- AG-ACT-1. Карточка (`Action`) строится кодом из ответа Go: `id = action_id` из Go, `tool = kind`, `args` — только то, что вернул Go (безопасные для показа), `status`, `result`. Поля карточки от модели не берутся.
- AG-ACT-2. Если Go не вернул `action_id` (например, отказ на `prepare_action`), карточки нет. Агент не придумывает ID; причину отказа объясняет текст ответа.
- AG-ACT-3. Допустимые статусы: `needs_confirmation`, `running`, `done`, `denied`, `failed`, `unknown`. Любое другое значение от Go превращается в `unknown`.
- AG-ACT-4. Отказ `policy_denied` на `execute_action` → `denied`; другие ошибки инструмента → `failed`; карточка использует `action_id` из аргументов вызова, прошедших проверку AG-ACT-6.
- AG-ACT-5. Только `prepare_action` и `execute_action` порождают карточки; прочие инструменты — нет.

**Подтверждение**
- AG-ACT-6. `execute_action` выполняется только если в запросе есть `confirmed_action_id` и `args.action_id` ему равен. Иначе вызов блокируется кодом (backend не вызывается), модель получает `not_confirmed`, карточка не создаётся.
- AG-ACT-7. У модели нет инструмента подтверждения, и она не может изменить `args` уже подготовленного действия: изменение требует нового `prepare_action`, нового `action_id` и нового подтверждения.

**Неизвестный исход**
- AG-ACT-8. Сбой связи или таймаут при `execute_action` → карточка `unknown` (с `action_id` из запроса), ответ с `error.code = tool_outcome_unknown`, `retryable = false`. Модель после этого не вызывается, повторный `execute_action` не делается, заменяющее действие не создаётся.
- AG-ACT-9. Статус `unknown` от Go трактуется так же (AG-ACT-8). Статус `running` передаётся как есть без ошибки: второй запуск не производится.
- AG-ACT-10. Тексты ответа не утверждают, что действие выполнено, пока инструмент не вернул `done` (system-промпт).

## Сценарии
1. *Черновик.* «Оформи отгул 1 декабря» → `prepare_action(kind, args)` → карточка `needs_confirmation` с `id` из Go.
2. *Подтверждение.* Запрос с `confirmed_action_id = A`, `message = ""` → `execute_action(A)` → карточка `done` с `result`.
3. *Подмена ID.* Модель пытается выполнить `execute_action(B)` при `confirmed_action_id = A` → вызов блокируется, карточки нет.
4. *Нет подтверждения.* Обычное сообщение, модель вызывает `execute_action` → блокируется.
5. *Отказ по правам.* `prepare_action` → `policy_denied`, `action_id` нет → карточки нет, пользователю — объяснение.
6. *Обрыв при исполнении.* Таймаут `execute_action` → карточка `unknown`, `tool_outcome_unknown`; пользователю предлагается проверить статус, а не повторять.

## Критерии приёмки и тесты
| Требование | Тест |
|---|---|
| AG-ACT-1 | `test_prepare_action_builds_card_from_backend_result`, `test_full_slice_prepare_action_through_mock_mcp` |
| AG-ACT-2 | `test_policy_denied_is_explained_not_failed`, `test_invalid_args_marks_action_failed`, `test_prepare_success_without_action_id_has_no_card`, `test_execute_error_without_action_id_has_no_card` |
| AG-ACT-3 | `test_execute_status_passthrough`, `test_unexpected_backend_status_becomes_unknown`, `test_action_accepts_contract_statuses` |
| AG-ACT-4 | `test_execute_denied_keeps_go_action_id` |
| AG-ACT-5 | `test_execute_and_generic_tool_mapping` |
| AG-ACT-6 | `test_execute_only_for_confirmed_action` |
| AG-ACT-8, 9 | `test_execute_transport_failure_is_unknown_and_not_retried`, `test_execute_status_passthrough[unknown]` |
| Сквозной поток | `test_confirmed_action_executes` |

## Пробелы
- Конкретные `kind` и схемы `args`/`result` не заданы (ждём сценарии). Агент передаёт Go любой `kind`, допустимость решает Go.
- Форма отказа на `prepare_action` (есть ли `action_id` у отклонённого черновика) с backend не согласована; принято AG-ACT-2. При изменении договорённости — пересмотреть.
- AG-ACT-7 обеспечивается архитектурой (нет такого инструмента) и серверной проверкой Go; отдельного теста на агентской стороне нет.
- Идемпотентность и срок подтверждения (15 мин) — на стороне Go, агентом не проверяются.
