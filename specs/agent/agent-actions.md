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

**Формат результата MCP** (`../backend-agent-decisions.md` §5, контракт 1.0.1)
- AG-ACT-0. `prepare_action`, `execute_action`, `get_action` возвращают `structuredContent = {ok, action, error}`. Код ветвится по `ok` и `error.code`, текст ошибки не разбирает. Успех: `isError=false`, `ok=true`, `action` заполнен. Ошибка: `isError=true`, `ok=false`, `error = {code, message, retryable, details[]}`. Для инструментов без такой оболочки (например `get_current_user`) действует общий разбор: `isError` или `{"error": …}` → ошибка.

**Карточки**
- AG-ACT-1. Карточка (`Action`) — это `structuredContent.action`, перенесённый кодом без изменений: `id` (action_id из Go), `kind` (бизнес-операция), `tool` (всегда `execute_action`), `args` (безопасные для показа), `status`, `result`. Поля карточки от модели не берутся. Карточка с пустым `id` или `kind` не создаётся.
- AG-ACT-2. Нет `action` или `action.id` (отказ `permission_denied`, `invalid_arguments`, `action_not_found` и т. п.) — карточки нет, SSE `action` не отправляется. Агент ничего не придумывает; причину объясняет текст ответа. Карточки других действий в этом обращении сохраняются. Повторная карточка с тем же `id` заменяет прежнюю, а не дублирует.
- AG-ACT-3. Допустимые статусы: `needs_confirmation`, `running`, `done`, `denied`, `failed`, `unknown`. Любое другое значение от Go превращается в `unknown`.
- AG-ACT-4. Ошибка инструмента с `action` (существующее действие, доступ проверен Go) → карточка из этого `action` как есть; статус задаёт Go. Ошибка без `action` → карточки нет. Модель получает `error.code`, `message`, `details` и ветвится по ним: `invalid_arguments` → уточняющий вопрос по `details`, `permission_denied` → остановка без попыток обхода.
- AG-ACT-5. Только `prepare_action` и `execute_action` порождают карточки; прочие инструменты — нет.

**Подтверждение**
- AG-ACT-6. `execute_action` выполняется только если в запросе есть `confirmed_action_id` и `args.action_id` ему равен. Иначе вызов блокируется кодом (backend не вызывается), модель получает `not_confirmed`, карточка не создаётся.
- AG-ACT-7. У модели нет инструмента подтверждения, и она не может изменить `args` уже подготовленного действия: изменение требует нового `prepare_action`, нового `action_id` и нового подтверждения.

**Неизвестный исход**
- AG-ACT-8. Сбой связи или таймаут при `execute_action` → ответ с `error.code = tool_outcome_unknown`, `retryable = false`. Если `kind` этого `action_id` известен из карточки текущего обращения, добавляется карточка `unknown`; иначе карточки нет (`kind` не придумываем), состояние восстановит Go по своим записям. Модель после этого не вызывается, повторный `execute_action` не делается, заменяющее действие не создаётся.
- AG-ACT-9. `error.code = outcome_unknown` и/или `action.status = unknown` от Go трактуются так же (AG-ACT-8); карточка берётся из `action` ответа. Статус `running` передаётся как есть без ошибки: второй запуск не производится.
- AG-ACT-10. Тексты ответа не утверждают, что действие выполнено, пока инструмент не вернул `done` (system-промпт).

## Сценарии
1. *Черновик.* «Оформи отгул 1 декабря» → `prepare_action(kind, args)` → карточка `needs_confirmation` с `id` из Go.
2. *Подтверждение.* Запрос с `confirmed_action_id = A`, `message = ""` → `execute_action(A)` → карточка `done` с `result`.
3. *Подмена ID.* Модель пытается выполнить `execute_action(B)` при `confirmed_action_id = A` → вызов блокируется, карточки нет.
4. *Нет подтверждения.* Обычное сообщение, модель вызывает `execute_action` → блокируется.
5. *Отказ по правам.* `prepare_action` → `isError=true`, `permission_denied`, `action = null` → карточки нет, пользователю — объяснение.
7. *Неверные аргументы.* `invalid_arguments` с `details[field=args.date]` → карточки нет, агент просит указать дату.
6. *Обрыв при исполнении.* Таймаут или `outcome_unknown` при `execute_action` → `tool_outcome_unknown`, карточка `unknown` (если есть из Go); пользователю предлагается проверить статус, а не повторять.

## Критерии приёмки и тесты
| Требование | Тест |
|---|---|
| AG-ACT-0 | `test_envelope_*` (`test_mcp_client.py`) |
| AG-ACT-1 | `test_prepare_action_builds_card_from_backend_result`, `test_full_slice_prepare_action_through_mock_mcp` |
| AG-ACT-2 | `test_permission_denied_is_explained_without_card`, `test_invalid_arguments_gives_details_to_model`, `test_prepare_success_without_action_id_has_no_card`, `test_execute_error_without_action_id_has_no_card`, `test_card_with_same_id_is_replaced` |
| AG-ACT-3 | `test_execute_status_passthrough`, `test_unexpected_backend_status_becomes_unknown`, `test_action_accepts_contract_statuses` |
| AG-ACT-4 | `test_execute_error_with_action_keeps_go_card` |
| AG-ACT-5 | `test_execute_and_generic_tool_mapping` |
| AG-ACT-6 | `test_execute_only_for_confirmed_action` |
| AG-ACT-8, 9 | `test_execute_transport_failure_is_unknown_and_not_retried`, `test_transport_failure_without_known_kind_has_no_card`, `test_outcome_unknown_keeps_card_and_stops`, `test_execute_status_passthrough[unknown]` |
| Сквозной поток | `test_confirmed_action_executes` |

## Пробелы
- Конкретные `kind` и схемы `args`/`result` не заданы (ждём сценарии). Агент передаёт Go любой `kind`, допустимость решает Go. `create_leave` в моке и FakeLLM — временное имя.
- Форма отказа на `prepare_action` согласована с backend (контракт 1.0.1): `action = null`, карточки нет.
- AG-ACT-7 обеспечивается архитектурой (нет такого инструмента) и серверной проверкой Go; отдельного теста на агентской стороне нет.
- Идемпотентность и срок подтверждения (15 мин) — на стороне Go, агентом не проверяются.
