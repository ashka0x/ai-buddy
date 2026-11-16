# QA/DevOps Report — 16.11.2026

## 1. Область ответственности

Проверка инфраструктуры проекта AI-buddy:
- Docker и Docker Compose;
- сборка контейнеров;
- запуск PostgreSQL и Redis;
- применение миграций;
- запуск Go API и Python Agent;
- HTTP healthchecks;
- совместимость Python MCP SDK с Go MCP server;
- состояние Git-ветки.

## 2. Окружение

| Компонент | Версия / состояние |
|---|---|
| OS | Ubuntu |
| Go | 1.26.8 |
| Docker Desktop Engine | 29.9.3 |
| Docker Compose | v5.7.0 |
| Python MCP SDK | 2.3.0 |
| Git branch | feat/devops-compose-integration |

## 3. Результаты проверок

| Проверка | Команда | Результат |
|---|---|---|
| Конфигурация Compose | `make docker-check` | PASS |
| Сборка API и Agent | `docker compose build api agent` | PASS |
| Запуск PostgreSQL и Redis | `docker compose up -d --wait postgres redis` | PASS |
| Применение миграций | `make migrate-up` | PASS |
| Версия миграций | `make migrate-version` | 4 |
| Запуск Go backend | `make backend-up` | PASS |
| Запуск Python Agent | `docker compose up -d --wait agent` | PASS |
| Agent healthcheck | `GET /health` | HTTP 200 |
| API healthcheck | `GET /healthz` | HTTP 200 |
| MCP interoperability | `make test-mcp-python` с Python из `agent/.venv` | PASS |

## 4. Состояние контейнеров

По результатам `docker compose ps` все четыре сервиса находились в состоянии Up (healthy):

- `agent` — Python Agent, порт 8000;
- `api` — Go backend, порт 8080;
- `postgres` — PostgreSQL;
- `redis` — Redis.

Порты HTTP-сервисов опубликованы на localhost.

## 5. HTTP healthchecks

- Agent: `GET http://localhost:8000/health` — HTTP 200, `{"status":"ok"}`.
- Go API: `GET http://localhost:8080/healthz` — HTTP 200, `{"status":"ok"}`.

Healthchecks подтверждают доступность HTTP-сервисов, но не доказывают работоспособность всех бизнес-сценариев.

## 6. Проверка MCP interoperability

Команда:

`make test-mcp-python MCP_PYTHON="$(pwd)/agent/.venv/bin/python"`

Результат:
- `TestPythonMCPInterop` — PASS;
- время выполнения — около 1,56 секунды;
- Python SDK успешно согласовал протокол с Go MCP server.

Во время теста выводились предупреждения `401 unauthorized`. Сам тест завершился успешно.

Проверка использует настоящий HTTP MCP endpoint, но хранилища подменяются in-memory реализациями.

Это подтверждает совместимость Python MCP SDK и Go MCP handler, но не является полным E2E-тестом приложения.

## 7. Конфигурация и безопасность

- Локальный `.env` создан на основе `.env.example`.
- `AGENT_SERVICE_TOKEN` сгенерирован локально.
- Права доступа к `.env` установлены в `600`.
- `.env` исключён из Git.
- Секреты не включены в отчёт.
- В `.env.example` по умолчанию используется `LLM_PROVIDER=fake`.

## 8. Git

- Рабочая ветка: `feat/devops-compose-integration`.
- До создания отчёта рабочая директория была чистой.
- Изменения приложения в ходе инфраструктурных проверок не вносились.

## 9. Что пока не проверено

1. Полный пользовательский сценарий Agent → Go API → PostgreSQL/Redis → выполнение действия.
2. Полный E2E с реальными хранилищами и подтверждением бизнес-действия.
3. Работа Frontend: отдельный frontend-сервис в текущем Compose не обнаружен.
4. Работа с внешней LLM в режиме `openai_compat`.
5. Полный повторный запуск всех тестов Python и Go в рамках этой QA-сессии.

## 10. Итог

Основная инфраструктура проекта успешно собрана и запущена.
PostgreSQL, Redis, Go API и Python Agent работают в Docker Compose и проходят healthchecks.
Совместимость Python MCP SDK 2.3.0 с Go MCP server подтверждена тестом `TestPythonMCPInterop`.
Полный E2E пользовательского сценария с реальными хранилищами остаётся отдельной задачей.
