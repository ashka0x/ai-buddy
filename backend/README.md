# Go backend

HTTP API для пользовательского чата и MCP-сервер для Python-агента.
Пользователи и история хранятся в PostgreSQL, сессии и `run_token` — в Redis.

В этой ветке реализованы вход/выход, диалоги, история с источниками и ошибками,
JSON/SSE-ответы, MCP `get_current_user`, `prepare_action`, `get_action`, `execute_action`.
Сценарий `create_leave` проходит подготовку, явное HTTP-подтверждение, отправку
в корпоративный mock и сохранение результата. Полный путь с настоящим Python
проверяется интеграционным тестом без внешней модели.

## Требования

- Docker Engine или Docker Desktop с Compose для контейнеров и миграций.
- Go 1.26+ и Make для локального запуска и тестов.
- Python 3.12+ и зависимости `agent/uv.lock` для сквозных тестов. В Compose Python уже в образе.

Все команды ниже выполняются из корня репозитория.

## Настройка окружения

```bash
cp .env.example .env
openssl rand -hex 32
```

Вставить сгенерированное значение в `AGENT_SERVICE_TOKEN` файла `.env`.
Этот секрет должен совпадать у Go и Python. `.env` не добавляется в Git.

`.env` содержит адреса сети Compose: `postgres`, `redis`, `http://agent:8000`.
Сервис `api` получает файл через `env_file`; `make run` заменяет адреса на
`localhost` только для локального процесса Go. Прямой `go run` файл `.env` не читает.
В текущем окружении порты стандартные: API 8080, PostgreSQL 5432, Redis 6379.
Их смена требует согласовать слушающие сервисы, клиентов, healthcheck и проброс.
Пароль PostgreSQL в URL мигратора должен быть URL-safe; текущий пример подходит.

## Go в контейнере

```bash
make backend-up
make seed-demo
curl -i http://localhost:8080/healthz
```

`backend-up` собирает образ, применяет миграции и запускает Go с PostgreSQL/Redis.
`port-forwarder` этому режиму не нужен. `/healthz` подтверждает работу HTTP-сервера,
но не доступность Python и не готовность бизнес-сценария.

Полный запуск Go и Python:

```bash
make service-up
make seed-demo
```

Без Make, в том числе из Windows PowerShell: `docker compose run --rm demo-seed`
после `docker compose run --rm postgres-migrate up`.

`service-up` собирает `frontend`, `api` и `agent`, применяет миграции и ждёт готовности сервисов.
HTTP API: `http://localhost:8080`, Python health: `http://localhost:8000/health`.
Приложение с React frontend доступно на http://localhost:3000 — см. общий README.
Go отдаёт API; встроенной веб-страницы нет. По умолчанию используется `LLM_PROVIDER=fake`:
«Хочу отгул» → уточнение даты; «Хочу отгул на YYYY-MM-DD» → карточка.
Без доступного Python отправка сообщения вернёт `503`.

## Go локально

Остановить контейнер Go, если он уже занимает порт 8080:

```bash
make backend-stop
make env-port-forward
make migrate-up
make seed-demo
make run
```

`env-port-forward` поднимает хранилища и публикует их порты только на `127.0.0.1`.
Для вызова агента локальный Go ожидает Python по `http://localhost:8000`.

## Тестовые пользователи и API

`make seed-demo` явно добавляет две учётки с синтетическими данными. Это не миграция
и не регистрация пользователей; при обычном старте учётки не создаются.
Повторная загрузка не меняет существующие записи с теми же `id`.

| Логин | Пароль для демо | Пользователь | Команда |
|---|---|---|---|
| intern1 | intern-one-demo | u-1 | team-a |
| intern2 | intern-two-demo | u-2 | team-b |

```bash
curl -i http://localhost:8080/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"login":"intern1","password":"intern-one-demo"}'
```

Сохранить `access_token` из ответа в переменную текущего терминала:

```bash
read -r -s -p 'Session token: ' SESSION_TOKEN
echo
curl -i http://localhost:8080/api/auth/me \
  -H "Authorization: Bearer $SESSION_TOKEN"

curl -i -X POST http://localhost:8080/api/conversations \
  -H "Authorization: Bearer $SESSION_TOKEN"
```

Контракт всех маршрутов и SSE-событий: [backend-api.yaml](../specs/backend-api.yaml).
Вызовы `/mcp` используют отдельный `run_token`; пользовательская сессия для них
не подходит. Go выдаёт `run_token` только внутри обращения к агенту.

## Контракт действий для frontend

- `POST /api/conversations/{id}/messages` принимает `{ "message": "Хочу отгул на YYYY-MM-DD" }`.
- JSON и SSE `final` содержат `actions: []`. Каждая карточка содержит `id`, `tool`, `kind`, `args`, `status`, `result`.
- `POST /api/actions/{action_id}/confirm` — **без тела**, с пользовательским Bearer. Не отправлять `{}` или дату повторно.
- `GET /api/actions/{action_id}` возвращает `{ "action": ... }` из БД.
- `GET /api/conversations/{id}/actions` возвращает `{ "actions": [...] }` для восстановления после перезагрузки.
- При `done` результат содержит `leave_request_id`, `date`, `status: "submitted"`, `is_test_data: true`.
  Интерфейс показывает «Заявка отправлена», а не «Отгул одобрен».
- Владелец и диалог проверяются на сервере; чужие объекты возвращают `404`.
  Истёкший draft — `409 conflict`; занятый диалог — `409 conversation_busy`.
- Отдельные SSE action-события наружу не передаются: используйте `final.actions`.

Миграция `000005` добавляет таблицу синтетического корпоративного mock.
Одна заявка на `action_id`; конкурирующие вызовы не создают вторую заявку.
Правила и данные синтетические, не регламент Авито.

## Проверки

```bash
make help
make check
make race
make docker-check
```

Полный отчёт покрытия требует PostgreSQL, Redis, миграции 1–5 и зависимости Python-агента:

```bash
# Из корня репозитория; один раз установите зависимости: uv sync --project agent
make env-port-forward
make coverage
make coverage-check
make coverage-html
```

`make coverage` (то же, что `coverage-full` и совместимый `coverage-postgres`)
включает обычные Go-тесты, PostgreSQL integration, запуск/shutdown приложения,
настоящий Python `/chat`, MCP и Redis. Он создаёт `backend/coverage.out` и сразу
проверяет строгий порог >80%. Путь Python по умолчанию — абсолютный
`agent/.venv/bin/python`; другой задаётся через `MCP_PYTHON=/absolute/path/to/python`.
Root Makefile берёт настройки из `.env`, заменяя адреса хранилищ на localhost.

Локальная проверка 16 ноября 2026: **1319/1428 statements = 92,37%** по всем Go-пакетам,
включая `cmd/api`. Код с нулевым покрытием не исключается из подсчёта.
Python/frontend этим отчётом не измеряются. Это снимок, актуальный результат
получайте повторным запуском после изменений.

`coverage-html` только читает существующий полный `coverage.out` и строит
`coverage.html`, не перезапуская другой набор тестов. `coverage-check` проверяет
тот же профиль; проценты пакетов не усредняются, блоки coverpkg учитываются один раз.

Для быстрой проверки без внешних сервисов:

```bash
make coverage-unit
make coverage-unit-html
```

Эти команды создают отдельные `coverage-unit.out`/`coverage-unit.html` и **не меняют**
полный отчёт. Unit-only процент ниже, потому что хранилища и полный запуск приложения
измеряются интеграционными тестами. К этому отдельному отчёту общий порог не применяется.

Тесты интеграции создают собственные UUID-фикстуры и удаляют их при завершении.
Для повторяемых проверок рекомендуется отдельная тестовая база; команда не откатывает
миграции и не удаляет пользовательские данные. Репозитории отдельно: `make test-postgres`.

Python SDK можно проверить отдельно от полного агента:

```bash
make test-mcp-python MCP_PYTHON=/absolute/path/to/python
```

Указанный Python должен иметь `mcp==2.3.0`. Проверка поднимает настоящий HTTP MCP,
но подменяет хранилища; это не end-to-end тест приложения.

Отдельная проверка с настоящими PostgreSQL и Redis:

```bash
make env-port-forward
make migrate-up
make test-mcp-storage MCP_PYTHON="$(pwd)/agent/.venv/bin/python"
```

Используется исправленный `McpToolGateway` из самого Python-агента. Проверяются
вход через HTTP, сохранение сессии в Redis, выдача run_token, два параллельных
пользователя и отзыв токена через уже открытое MCP-соединение. Учётки создаются
самим тестом и удаляются после него. Модель и Python-маршрут `/chat` не запускаются.

Только после запуска исправленного Python и создания тестовых учёток:

```bash
TEST_LOGIN_1=intern1 TEST_PASSWORD_1=intern-one-demo \
TEST_LOGIN_2=intern2 TEST_PASSWORD_2=intern-two-demo \
make test-http
```

Этот opt-in smoke проверяет две сессии, изоляцию диалогов, параллельный JSON-чат,
историю и logout. Он создаёт диалоги в истории и не доказывает сам факт вызова
`get_current_user`: это нужно отдельно подтвердить по стороне MCP/агента.

Полная проверка сценария (Python запускается самим тестом, API-ключ не нужен):

```bash
make test-leave MCP_PYTHON="$(pwd)/agent/.venv/bin/python"
```

Проверяет настоящие Go → Python `/chat` → MCP, уточнение даты, двух пользователей,
подтверждение, запрет изменения аргументов, повтор confirm без второго run,
корпоративную запись в PostgreSQL, восстановление карточки/истории и SSE final.actions.
Для общего отчёта покрытия со сквозными тестами:

```bash
make coverage
make coverage-check
```

Workflow [backend.yml](../.github/workflows/backend.yml) выполняет Go-проверки,
race, миграции, реальные Python/Redis/PostgreSQL-тесты, проверку покрытия и сборку бинарника.
Он добавлен отдельно, чтобы не перезаписывать workflow Python из `main`.
Зелёный результат GitHub Actions можно подтвердить только после push и выполнения.

## Остановка

```bash
make backend-logs      # логи Go
make backend-stop      # остановить только Go в контейнере
make env-port-close    # закрыть доступ к хранилищам с хоста
make env-down          # удалить контейнеры и сеть, сохранив named volumes
```

## Ограничения

- Для одного диалога разрешён один активный запрос в пределах процесса Go.
  Блокировка не распределена между несколькими экземплярами приложения.
- Проверена интеграция с демонстрационной моделью. Новый живой прогон внешней LLM не выполнялся.
- Подтверждение не повторяет запуск агента. Если агент недоступен после фиксации confirm,
  карточка может остаться `needs_confirmation`; автоматического восстановления нет.
- После аварии между захватом исполнения и записью результата возможно состояние `running`.
  Оно не разрешает повтор операции; требуется сверка с `mock_leave_requests`.
- `unknown` означает неустановленный исход; автоматически повторять исполнение нельзя.
- Пользовательская сессия и `run_token` — разные полномочия; TTL
  `run_token` фиксирован: 180 секунд без продления, с отзывом после обращения.
- Тестовые пароли и корпоративные данные предназначены только для демонстрации.
