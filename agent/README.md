# agent/ — «мозг» AI-buddy

FastAPI-сервис: `POST /chat` → цикл LLM ↔ MCP-инструменты backend → ответ с карточками действий.
Контракт с backend: [`specs/agent-backend-contract.md`](../specs/agent-backend-contract.md).

## Версии
Python 3.12, `uv`, FastAPI, `mcp==2.3.0` (Python SDK, Streamable HTTP).

## Запуск
```bash
cd agent
cp .env.example .env   # задайте AGENT_SERVICE_TOKEN: без него /chat отвечает 503
uv sync
# терминал 1 — мок MCP-сервера backend (токен dev-token)
uv run python -m tests.mock_mcp.server
# терминал 2 — агент
uv run uvicorn app.api.main:app --port 8000
```
Проверка:
```bash
curl -s localhost:8000/health
curl -s -X POST localhost:8000/chat -H 'Content-Type: application/json' \n  -H "Authorization: Bearer $AGENT_SERVICE_TOKEN" -d '{
  "request_id":"r-1","conversation_id":"c-1",
  "user":{"id":"u-1","role":"intern","team_id":"t-3"},
  "message":"request leave","execution_context":{"run_token":"dev-token"}}'
```
Ожидаемо: `actions[0].status = "needs_confirmation"`.

С `LLM_PROVIDER=fake` работает `DemoLLM`: отгул и идентификация обрабатываются
по правилам, остальные вопросы передаются в поиск по базе знаний. Внешних запросов нет.

## LLM-провайдер
Выбран **OpenRouter** (OpenAI-совместимый Chat Completions API), `LLM_PROVIDER=openai_compat`. Yandex AI Studio отпал: в регионе KZ у Yandex Cloud нет генерации текста (код с `LLM_FOLDER_ID` оставлен для других регионов).

| Переменная | Значение |
|---|---|
| `LLM_BASE_URL` | `https://openrouter.ai/api/v1` |
| `LLM_MODEL` | `anthropic/claude-haiku-5.5` (нужна модель с tool calling) |
| `LLM_API_KEY` | ключ OpenRouter, только в `.env` |
| `LLM_SYSTEM_CERTS` | `true`, если корпоративный прокси подменяет TLS (`CERTIFICATE_VERIFY_FAILED`): берутся сертификаты из системного хранилища |

Запросы идут в OpenRouter, в промпт попадают только данные из контекста стажёра, `run_token` не передаётся. Без ключа можно работать на `LLM_PROVIDER=fake`.

Живая проверка (текст + tool calling): `uv run python scripts/llm_smoke.py`. Тесты не читают `.env` и в сеть не ходят.

## Тесты и покрытие
```bash
uv run pytest        # отчёт в терминале, htmlcov/index.html, coverage.xml
uv run ruff check .
```
Считается только `app/` (без тестов); порог 85% — сборка падает ниже него.

## Docker
```bash
docker build -t ai-buddy-agent .
docker run -p 8000:8000 --env-file .env ai-buddy-agent
```

## Безопасность
`run_token` — `SecretStr`, не попадает в промпт и логи; MCP-клиент создаётся на каждое сообщение.

## SSE
`Accept: text/event-stream` на `POST /chat` возвращает поток `status` → `action` → `final` (или `error`), см. `specs/agent-api.yaml`.
Контрактный тест `tests/test_contract_yaml.py` проверяет ответы по схемам из этого файла.

## База знаний (RAG)
`app/rag/data/*.json` загружаются целиком при старте. `docs.json` — синтетические примеры, `checklist.json` — чек-лист стажёра из материалов кейса (листы «Материалы для всех» и «Backend»); каждый фрагмент помечен «не регламент Авито», `is_test_data=true`. Пункты для наставника видны только ролям `mentor`/`admin`. Поиск — BM25 по словам (префикс 5 символов, заголовок вдвое весомее), без векторов; ACL применяется до ранжирования и до статистики корпуса.

## Docker Compose
Общий Compose-файл находится в корне репозитория. Подготовьте корневой `.env`
из `.env.example`, заполните `AGENT_SERVICE_TOKEN` и выполните из корня:

```bash
make service-up seed-demo
```

Команда запускает настоящий Go backend, Python-агента, PostgreSQL и Redis,
применяет миграции и добавляет демо-аккаунты. Python вызывает Go MCP по
`http://api:8080/mcp`; отдельный `mock-backend` в общем Compose не используется.
По умолчанию `LLM_PROVIDER=fake`; React frontend запускается вместе с сервисами
и доступен на http://localhost:3000.
Внешние адреса, основной сценарий и остановка описаны в [общем README](../README.md).
Мок MCP из раздела «Запуск» нужен только для отдельной разработки Python.
