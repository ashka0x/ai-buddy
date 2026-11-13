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
