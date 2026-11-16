# HANDOFF — состояние проекта на 13.11.2026

Точка входа для того, кто продолжает работу (человек или Claude Code) на другом компьютере. Секретов здесь нет.
Общий контекст и требования кейса — в [`CLAUDE.md`](CLAUDE.md), запуск и проверка — в [`README.md`](README.md).

## Где мы
- Ветка `feat/agent-p2` (последний коммит на момент записи — `3c51b9b`), PR в `main` открыт вручную (`gh` на машине автора не было).
- В репозитории только `agent/` (Python, FastAPI) и `specs/`. Корневой `docker-compose.yml` (agent + мок backend) есть и проверен в контейнерах. Backend (Go), frontend, БД — **ещё нет**.
- Прогресс по агенту: P0–P2 по контракту бэкендера, RAG с ACL, LLM через OpenRouter, SDD-спеки, набор вопросов, оценочный прогон.

## Что готово и проверено
| Область | Состояние | Где |
|---|---|---|
| HTTP-сервис `POST /chat` | JSON и SSE, Bearer-авторизация, строгая валидация, лимиты, 503 без LLM | `agent/app/api/` |
| Цикл LLM ↔ MCP | до 5 вызовов LLM, 8 MCP-вызовов, бюджет 120 с, понятные сбои | `agent/app/orchestrator/loop.py` |
| Действия | `prepare_action` → подтверждение → `execute_action`; ID карточки только от Go | `specs/agent/agent-actions.md` |
| Права | `user_id`/`team_id`/`owner_id` вырезаются из аргументов моделей; `run_token` не в промпте и логах | `specs/agent/agent-access.md` |
| RAG | поиск с ACL (роль, видимость, команда, владелец) до ранжирования; учебный чек-лист, 47 фрагментов | `agent/app/rag/` |
| LLM | OpenRouter, `anthropic/claude-haiku-5.5`; живой прогон: текст, tool calling, `prepare_action`, таймаут | `agent/app/llm/` |
| Тесты | 169 тестов, покрытие ≈ 99% (порог 85%), без сети и без чтения `.env` | `agent/tests/` |
| Оценка модели | сценарий «отгул»: 13.11 — 25/25; 14.11 на контракте 1.0.1 и BM25 — 15/15 (5 случаев × 3) | `agent/scripts/eval_scenarios.py`, `specs/agent/scenario-leave.md` |
| Спеки (SDD) | цикл, действия, RAG, доступ, сценарий «отгул»; у требований есть трассировка на тесты | `specs/agent/` |

## CI
`.github/workflows/ci.yml`: job `agent` (`uv sync --frozen`, `ruff`, `pytest` с порогом 85%, отчёт `coverage-report`) и job `docker` (`docker compose config` + `build`). Файл написан без запуска в GitHub Actions: все его команды я прогонял локально по отдельности, но сам workflow заработает или упадёт только на первом PR.

## Что НЕ проверено
- **Docker на реальной сети.** Compose проверен 14.11 в песочнице с TLS-прокси (образы собирались с подмонтированным CA, сами Dockerfile без него). На обычной машине сборка не запускалась; `uv` ставится из PyPI (`pip install uv==…`), а не из ghcr.io.
- **Интеграция с реальным Go-бэкендом** (MCP Streamable HTTP, токены, SSE, отмена). Агент проверен только на моке `agent/tests/mock_mcp/server.py`. Бэкендер 15.11 проверил Python `mcp==2.3.0` → Go handler (SDK v1.8.0) по HTTP с подменёнными хранилищами (раздел 8 решений); найденная несовместимость legacy-handshake исправлена в `McpToolGateway` (подключение через `mcp.Client`, `asyncio.timeout`; тесты отмены и таймаута есть). `McpToolGateway` 16.11 прогнан против Go-хендлера (in-memory хранилища): list_tools, get_current_user, отказ по неверному токену, внешняя отмена. Полный прогон «агент → Go с PostgreSQL/Redis» не выполнялся.

## Что делать дальше (по важности для кейса)
1. **Дополнить корневой `docker-compose.yml`** сервисами backend (Go), frontend, PostgreSQL, Redis; сейчас в нём agent и мок. Без запуска одной командой по README кейс даёт 0 баллов. Когда появится Go-backend, мок убрать, `BACKEND_MCP_URL` указать на него.
2. **Интеграция с Go-бэкендом**, как только он появится в репозитории. Согласовать `kind`/`args` отгула: в моке `create_leave`, живая модель выбрала `time_off` с полями `date`, `type`.
3. **Поиск RAG:** сделан (BM25, вес заголовка, стоп-слова корпуса по разрешённым фрагментам). Дальше при росте базы — морфология или эмбеддинги.
4. Тестовые учётки, видео «от запроса до результата», презентация PDF — общие задачи команды.

## Как подключить Go-бэкенд
Контракт: `specs/agent-api.yaml` (HTTP Go → Agent) и `specs/backend-agent-decisions.md` (MCP, действия, лимиты). Образец MCP-сервера в нужном формате ответов — `agent/tests/mock_mcp/server.py`. Агент уже работает по контракту 1.0.1.
1. Код в `backend/`, ветка на задачу, PR в `main`.
2. В корневом `docker-compose.yml` есть закомментированный сервис `backend` и инструкция: подставить `BACKEND_MCP_URL` агента, убрать мок.
3. Первая проверка связи (раздел 8 решений): `get_current_user`, 401 без токена, два параллельных пользователя, SSE `status → final`. Совместимость пары по HTTP проверена бэкендером на подменённых хранилищах; повторить `TestPythonMCPInterop` с `MCP_PYTHON=agent/.venv/bin/python` на новом шлюзе.
4. Согласовать реальный `kind` и схему `args` для отгула; в моке и демо-LLM временно `create_leave`.

## Как развернуть на новом компьютере
Нужны `git` и [`uv`](https://docs.astral.sh/uv/) (Python 3.12 подтянется сам).

```bash
git clone https://github.com/roosevelt-jobs/avito-ai-buddy.git
cd avito-ai-buddy && git checkout feat/agent-p2   # или main после слияния PR
cd agent
uv sync
cp .env.example .env
```

В `agent/.env` задать:
```
AGENT_SERVICE_TOKEN=<любая длинная случайная строка>
LLM_PROVIDER=openai_compat
LLM_BASE_URL=https://openrouter.ai/api/v1
LLM_MODEL=anthropic/claude-haiku-5.5
LLM_API_KEY=<ключ OpenRouter — получить у владельца, не хранить в git и не слать в чатах>
# Только за корпоративным TLS-прокси (ошибка CERTIFICATE_VERIFY_FAILED):
LLM_SYSTEM_CERTS=true
```
Без ключа можно работать на `LLM_PROVIDER=fake` (заготовленный демо-сценарий, без сети).

Проверка по порядку:
```bash
uv run pytest                              # 169 passed, 1 xfailed, покрытие ≈ 99%
uv run ruff check .
uv run python -X utf8 scripts/llm_smoke.py # живая проверка LLM (платно, копейки)
uv run python -X utf8 scripts/eval_scenarios.py 3   # оценка сценария «отгул» на живой модели
```
Запуск сервиса вручную — в [`README.md`](README.md) (мок MCP и агент в двух терминалах) или `docker compose up --build` из корня.

## Договорённости
- Ветка на задачу, PR в `main`, напрямую в `main` не пушить. Каждая фича — с тестами (нужно покрытие > 80%).
- Секреты только в `.env` (в `.gitignore`), в репозитории — `.env.example` без значений.
- Данные только синтетические; учебные материалы не выдавать за регламенты Авито (в ответах пометка «тестовые данные»).
- Решения агента там, где контракт молчит, — `agent/CLAUDE.md`, раздел «Принятые решения агента». Вопросы к бэкендеру отложены: он отталкивается от наших решений.
- Изменение поведения агента: сначала правка спеки в `specs/agent/`, затем тест, затем код.

## Грабли окружения (Windows, корпоративная сеть)
- `uv` на корпоративном прокси: добавлять `--system-certs` (`uv sync --system-certs`).
- Python/httpx: `CERTIFICATE_VERIFY_FAILED` → `LLM_SYSTEM_CERTS=true` в `.env`.
- `curl` на Windows: `--ssl-no-revoke`; кириллицу в теле слать из UTF-8 файла (`--data-binary @file.json`), не через `-d`.
- `python -I` игнорирует `PYTHONIOENCODING`; для UTF-8 в stdout использовать `-X utf8`.
- `pkill` и `gh` нет; процессы по порту останавливать через PowerShell (`Get-NetTCPConnection` → `Stop-Process`), PR открывать по ссылке `https://github.com/roosevelt-jobs/avito-ai-buddy/compare/main...feat/agent-p2?expand=1`.

## Стоимость LLM
`anthropic/claude-haiku-5.5` на OpenRouter: $0,10 за 1M входных и $0,50 за 1M выходных токенов. Один запрос стажёра ≈ $0,0007 (оценка); 1000 запросов ≈ $0,65.
