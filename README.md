# AI-buddy — ИИ-наставник для стажёров Авито

Прототип для хакатона Hack&Change 2026 (кейс Авито). Помощник отвечает стажёру на вопросы о команде и процессах, показывает этапы адаптации и **выполняет действия** через корпоративные сервисы (или их имитацию), например оформляет отгул, с подтверждением пользователя.

> **Статус сборки.** В репозитории сейчас готов и проверен только сервис `agent/`. Backend (Go), frontend, mocks и `docker-compose.yml` ещё не добавлены, поэтому запуск «одной командой» пока невозможен. Разделы ниже, которые от них зависят, помечены **TODO**. Чек-лист для сдачи — в конце файла.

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

### Docker Compose (только agent + мок backend)

```bash
cd agent
docker compose up --build    # агент на http://localhost:8000, мок MCP — внутри сети compose
```

Без `.env` работает на `LLM_PROVIDER=fake` и dev-токене `AGENT_SERVICE_TOKEN=dev-service-token`; для OpenRouter задайте переменные из `agent/.env.example`. Проверочный `curl` — как выше, с `Authorization: Bearer dev-service-token` и `run_token` = `dev-token`.

**Не проверено:** Docker на машине автора не установлен, `docker compose` не запускался. Та же связка «мок + агент» проверена без контейнеров (ответ `needs_confirmation`). Общий compose для всех сервисов (Go-backend, frontend) появится позже.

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

1. Запустить агент и мок MCP (см. выше), `GET /health` → ок.
2. **Действие с подтверждением:** запрос «request leave» от `intern` → `needs_confirmation`; повторный запрос с `confirmed_action_id` → `execute_action`.
3. **Права:** отказ backend (в моке — действие `forbidden_kind`) → статус `denied` без карточки действия (покрыто автотестами); фрагменты RAG для `mentor` не попадают в ответ стажёру (`tests/test_rag.py`).
4. **Знания:** вопрос о чек-листе («как настроить avito-cli», «защита персональных данных») → ответ с `sources` и пометкой тестовых данных.
5. **Сбои:** без токена → 401, без LLM-провайдера → 503, неверный `Accept` → 406.
6. **Потоковый ответ:** `Accept: text/event-stream` → события `status` → `action` → `final`.

## Тесты и покрытие

```bash
cd agent
uv run pytest          # 147 тестов; отчёт в терминале, htmlcov/index.html, coverage.xml
uv run ruff check .
```

Считается только код `app/` (без тестов и зависимостей), порог сборки — 85%; сейчас ≈ 99%. Тесты не ходят в сеть (FakeLLM, мок MCP). Покрытие backend и frontend добавится по мере их появления.

## Спецификации (SDD)

- [`specs/agent-api.yaml`](specs/agent-api.yaml) — OpenAPI Go → Agent.
- [`specs/agent-backend-contract.md`](specs/agent-backend-contract.md), [`specs/backend-agent-decisions.md`](specs/backend-agent-decisions.md) — контракт и принятые решения.
- [`specs/agent/`](specs/agent/) — поведение агента: цикл, действия, RAG, доступ; у каждого требования указан покрывающий тест.

## Ограничения прототипа

- Поиск по базе знаний — пересечение слов, без векторов.
- Интеграция агента с реальным Go-бэкендом не проверялась (только мок MCP).
- Отмена цикла при обрыве соединения реализована для SSE, для JSON-режима нет.
- Чувствительные персональные данные и финансовые операции вне скоупа.

## Чек-лист сдачи

- [x] Агент: код, тесты, покрытие > 80%, SDD-спеки, `.env.example`
- [ ] Backend (Go), БД, авторизация, MCP-сервер
- [ ] Frontend (чат, прогресс адаптации)
- [ ] Mocks сервисов Авито
- [ ] Общий `docker-compose.yml` для всех сервисов (для agent + мок есть в `agent/`, не проверен)
- [ ] Тестовые учётки
- [ ] Видео «от запроса до результата», презентация в PDF
