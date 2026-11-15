# AI-buddy — ИИ-наставник для стажёров Авито

Прототип для хакатона Hack&Change 2026 (кейс Авито). Помощник отвечает стажёру на вопросы о команде и процессах, показывает этапы адаптации и **выполняет действия** через корпоративные сервисы (или их имитацию), например оформляет отгул, с подтверждением пользователя.

> **Статус сборки.** Запуск одной командой работает для связки `agent` + мок backend: `docker compose up --build` из корня (проверено в контейнерах). Backend (Go), frontend и БД ещё не добавлены; разделы ниже, которые от них зависят, помечены **TODO**. Чек-лист для сдачи — в конце файла.

## Архитектура

```
frontend/   React + TypeScript — чат и экран прогресса          (TODO)
backend/    Go: API, роли, история, MCP-сервер с инструментами  (TODO)
agent/      Python (FastAPI): цикл LLM ↔ инструменты, RAG       (готово)
mocks/      имитации сервисов Авито                              (TODO)
specs/      SDD-спецификации и контракты
```

Поток запроса: frontend → backend (кто пишет, роль, история) → `agent` (RAG + цикл LLM) → MCP-инструменты в backend (права, выполнение) → agent → backend (сохранение) → frontend (ответ, источники, карточка действия).

Ключевые решения:
- LLM только выбирает инструмент и аргументы. **Права проверяет и действие выполняет backend**; агент подтвердить действие сам не может (двухфазно: `prepare_action` → подтверждение в UI → `execute_action`).
- Доступ к инструментам — по одноразовому `run_token` из запроса, MCP-клиент создаётся на каждое сообщение, токен не попадает в промпт и логи.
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

TODO: появятся вместе с backend. Для проверки агента используется роль в теле запроса (`intern`, `mentor`, `admin`) и токен мока `dev-token`.

Данные базы знаний (`agent/app/rag/data/`): синтетические документы и учебный чек-лист стажёра из материалов кейса. Фрагменты для наставника (`mentor`/`admin`) стажёру недоступны.

## Порядок проверки

1. `docker compose up --build` (или ручной запуск выше), `GET /health` → ок.
2. **Действие с подтверждением:** запрос «request leave» от `intern` → `needs_confirmation`; повторный запрос с `confirmed_action_id` → `execute_action`, карточка `done` (в демо-режиме `fake` оба шага проходят без ключа LLM).
3. **Права:** отказ backend (в моке — действие `forbidden_kind`) → `permission_denied`, карточки действия нет (покрыто автотестами); фрагменты RAG для `mentor` не попадают в ответ стажёру (`tests/test_rag.py`).
4. **Знания:** вопрос о чек-листе («как настроить avito-cli», «защита персональных данных») → ответ с `sources` и пометкой тестовых данных.
5. **Сбои:** без токена → 401, без LLM-провайдера → 503, неверный `Accept` → 406.
6. **Потоковый ответ:** `Accept: text/event-stream` → события `status` → `action` → `final`.

## Тесты и покрытие

Для проверки качества кода используются:

- **Ruff** — статический анализ и проверка стиля Python-кода.
- **Pytest** — запуск автоматизированных тестов.
- **pytest-cov** — измерение покрытия кода тестами, включая ветвления.

### Локальный запуск

Из корневой папки проекта:

```bash
cd agent
uv sync --frozen
uv run ruff check .
uv run pytest -q
```

### Результаты локальной проверки

| Проверка | Результат |
|---|---|
| Ruff | All checks passed |
| Автоматизированные тесты | 190 passed |
| Упавшие тесты | 0 |
| Покрытие кода | 99,04% |
| Порог покрытия | 85% |

Покрытие рассчитывается для кода `agent/app/`, без тестов и зависимостей. Учитываются ветвления (`branch coverage`). Минимальный порог сборки — 85%.

### Непрерывная интеграция (CI)

GitHub Actions (`.github/workflows/ci.yml`) автоматически запускает проверки при каждом Pull Request:

1. Установка зависимостей через `uv sync --frozen`.
2. Проверка кода с помощью Ruff.
3. Запуск Pytest с измерением покрытия.
4. Формирование отчёта о покрытии (`coverage.xml`, `htmlcov`).
5. Сборка Docker-образов через `docker compose build`.

Отчёт о покрытии сохраняется как артефакт `coverage-report`, краткая сводка доступна в Summary запуска GitHub Actions.

Автотесты не обращаются к внешней сети и не требуют `.env`: используются FakeLLM и моки MCP.

Покрытие backend и frontend будет добавлено по мере их появления.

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
