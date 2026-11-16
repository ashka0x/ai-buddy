# AI-buddy — ИИ-наставник для стажёров Авито

Прототип для хакатона Hack&Change 2026 (кейс Авито). Помощник отвечает стажёру на вопросы о команде и процессах, показывает этапы адаптации и **выполняет действия** через корпоративные сервисы (или их имитацию), например оформляет отгул, с подтверждением пользователя.

- [Go backend: запуск, тестовые учётки, проверки и ограничения](backend/README.md).
- [HTTP/SSE API для frontend](specs/backend-api.yaml).
- [Python-агент](agent/README.md).

> **Статус сборки.** Реализованы Go backend, PostgreSQL, Redis и Python-агент.
> Go поддерживает авторизацию, диалоги, историю, JSON/SSE и MCP get_current_user.
> Полная интеграция Go ↔ Python ещё проверяется.
> Выполнение бизнес-действий и frontend пока не завершены.
> Инструкции запуска компонентов приведены ниже и в их README.

## Архитектура

```
frontend/   React + TypeScript — чат и экран прогресса          (TODO)
backend/    Go: авторизация, диалоги, история, JSON/SSE, MCP get_current_user
agent/      Python (FastAPI): цикл LLM ↔ инструменты, RAG       (реализован, интеграция с Go проверяется)
mocks/      имитации сервисов Авито                              (TODO)
specs/      SDD-спецификации и контракты
```

Поток запроса: frontend → backend (кто пишет, роль, история) → `agent` (RAG + цикл LLM) → MCP-инструменты в backend (права, выполнение) → agent → backend (сохранение) → frontend (ответ, источники, карточка действия).

Ключевые решения:
- LLM только выбирает инструмент и аргументы. **Права проверяет и действие выполняет backend**; агент подтвердить действие сам не может (двухфазно: `prepare_action` → подтверждение в UI → `execute_action`).
- Для каждого обращения Go выдаёт отдельный `run_token` со scope пользователя,
  диалога, запроса и разрешённых инструментов. TTL — 180 секунд без продления.
  После обращения токен отзывается; в промпт и логи он не передаётся.
- RAG фильтруется по правам (роль, видимость, команда, владелец) до ранжирования и до передачи текста модели.
- Все данные синтетические; материалы помечены «не регламент Авито».

## Версии

| Компонент | Версия |
|---|---|
| Python | 3.12 |
| Менеджер пакетов | `uv` |
| FastAPI | ≥ 0.115 |
| MCP Python SDK | `mcp==2.3.0` (Streamable HTTP) |
| Backend (Go), frontend, PostgreSQL, Redis | TODO |

## Запуск агента (работает сейчас)

Требуется `uv` и Python 3.12.

```bash
cd agent
cp .env.example .env     # задайте AGENT_SERVICE_TOKEN (иначе /chat отвечает 503)
uv sync
uv run python -m tests.mock_mcp.server      # терминал 1: мок MCP-сервера backend, токен dev-token
uv run uvicorn app.api.main:app --port 8000 # терминал 2: агент
```

Проверка:

```bash
curl -s localhost:8000/health
curl -s -X POST localhost:8000/chat -H 'Content-Type: application/json' \
  -H "Authorization: Bearer $AGENT_SERVICE_TOKEN" -d '{
  "request_id":"r-1","conversation_id":"c-1",
  "user":{"id":"u-1","role":"intern","team_id":"t-3"},
  "message":"request leave","execution_context":{"run_token":"dev-token"}}'
```

Ожидаемо: в ответе `actions[0].status = "needs_confirmation"`. Подробности — в [`agent/README.md`](agent/README.md).

### Docker Compose — запуск одной командой

Нужен только Docker (Compose v2). Из корня репозитория:

```bash
docker compose up --build    # агент: http://localhost:8000, мок MCP — внутри сети compose
```

Без настройки работает демо-режим: `LLM_PROVIDER=fake`, `AGENT_SERVICE_TOKEN=dev-service-token`. Чтобы подключить реальную модель, скопируйте `.env.example` в `.env` и заполните переменные (см. «Внешние API»). Остановить: `docker compose down`.

Проверка (демо-токены: служебный `dev-service-token`, `run_token` мока `dev-token`):

```bash
curl -s localhost:8000/health
# 1) черновик действия -> status needs_confirmation, id act-1
curl -s -X POST localhost:8000/chat -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer dev-service-token' -d '{
  "request_id":"r-1","conversation_id":"c-1",
  "user":{"id":"u-1","role":"intern","team_id":"t-3"},
  "message":"request leave","execution_context":{"run_token":"dev-token"}}'
# 2) подтверждение (в проде его фиксирует Go) -> execute_action -> status done
curl -s -X POST localhost:8000/chat -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer dev-service-token' -d '{
  "request_id":"r-2","conversation_id":"c-1",
  "user":{"id":"u-1","role":"intern","team_id":"t-3"},
  "message":"","confirmed_action_id":"act-1","execution_context":{"run_token":"dev-token"}}'
```

Состояние мока хранится в памяти: после перезапуска контейнера `act-1` не существует. Сервис `mock-backend` наружу порт не публикует.

## Внешние API (LLM)

| | |
|---|---|
| Сервис | OpenRouter (OpenAI-совместимый Chat Completions API, `https://openrouter.ai/api/v1`) |
| Модель | `anthropic/claude-haiku-5.5` — проверено живым прогоном 13.11.2026: текст, tool calling, `prepare_action`, таймаут LLM |
| Переменные окружения | `LLM_PROVIDER=openai_compat`, `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY` (за корпоративным TLS-прокси — ещё `LLM_SYSTEM_CERTS=true`) |
| Пример конфига | `agent/.env.example` (без секретов) |

Без ключа работает `LLM_PROVIDER=fake`: заготовленный демо-сценарий, без сети. Ключ хранится только в `.env`. Если провайдер не настроен, `/chat` отвечает 503.

## Тестовые учётные записи

После настройки окружения и запуска PostgreSQL:

    make seed-demo

| Логин | Пароль для локального демо |
|---|---|
| intern1 | intern-one-demo |
| intern2 | intern-two-demo |

Команда явно добавляет синтетические аккаунты. Автоматически при старте
приложения они не создаются. Подробности — в [backend/README.md](backend/README.md).

Данные базы знаний (`agent/app/rag/data/`): синтетические документы и учебный чек-лист стажёра из материалов кейса. Фрагменты для наставника (`mentor`/`admin`) стажёру недоступны.

## Порядок проверки

1. `docker compose up --build` (или ручной запуск выше), `GET /health` → ок.
2. **Действие с подтверждением:** запрос «request leave» от `intern` → `needs_confirmation`; повторный запрос с `confirmed_action_id` → `execute_action`, карточка `done` (в демо-режиме `fake` оба шага проходят без ключа LLM).
3. **Права:** отказ backend (в моке — действие `forbidden_kind`) → `permission_denied`, карточки действия нет (покрыто автотестами); фрагменты RAG для `mentor` не попадают в ответ стажёру (`tests/test_rag.py`).
4. **Знания:** вопрос о чек-листе («как настроить avito-cli», «защита персональных данных») → ответ с `sources` и пометкой тестовых данных.
5. **Сбои:** без токена → 401, без LLM-провайдера → 503, неверный `Accept` → 406.
6. **Потоковый ответ:** `Accept: text/event-stream` → события `status` → `action` → `final`.

## Тесты и покрытие

```bash
cd agent
uv run pytest          # 189 тестов; отчёт в терминале, htmlcov/index.html, coverage.xml
uv run ruff check .
```

Считается только код `app/` (без тестов и зависимостей), порог сборки — 85%; сейчас ≈ 99%. В GitHub Actions (`.github/workflows/ci.yml`) на каждый PR: `ruff`, `pytest` с отчётом о покрытии (артефакт `coverage-report`, сводка в Summary запуска) и `docker compose build`. Тесты не ходят в сеть (FakeLLM, мок MCP). Покрытие backend и frontend добавится по мере их появления.

### Go backend

    make check
    make race

С запущенным PostgreSQL, применёнными миграциями и доступом через port-forwarder:

    make coverage-postgres
    make coverage-check

Локальный результат от 16 ноября 2026: 86,42% statements по всем Go-пакетам,
включая cmd/api и репозитории. Workflow: .github/workflows/backend.yml.

Отчёты Go и Python измеряют разные области; их проценты не усредняются.

## Спецификации (SDD)

- [`specs/agent-api.yaml`](specs/agent-api.yaml) — OpenAPI Go → Agent.
- [`specs/agent-backend-contract.md`](specs/agent-backend-contract.md), [`specs/backend-agent-decisions.md`](specs/backend-agent-decisions.md) — контракт и принятые решения.
- [`specs/agent/`](specs/agent/) — поведение агента: цикл, действия, RAG, доступ; у каждого требования указан покрывающий тест.

## Ограничения прототипа

- Поиск по базе знаний — лексический BM25 с грубой нормализацией слов, без векторов и морфологии: перефразированные вопросы без общих слов не найдутся.
- Интеграция агента с реальным Go-бэкендом не проверялась (только мок MCP).
- Чувствительные персональные данные и финансовые операции вне скоупа.

## Чек-лист сдачи

- [x] Агент: код, тесты, покрытие > 80%, SDD-спеки, `.env.example`
- [ ] Backend (Go), БД, авторизация, MCP-сервер
- [ ] Frontend (чат, прогресс адаптации)
- [ ] Mocks сервисов Авито
- [x] Корневой `docker-compose.yml`: agent + мок backend (проверен в контейнерах); backend, frontend, БД добавить в него же
- [ ] Тестовые учётки
- [ ] Видео «от запроса до результата», презентация в PDF
