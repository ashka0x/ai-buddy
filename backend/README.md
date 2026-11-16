# Go backend

HTTP API для пользовательского чата и MCP-сервер для Python-агента.
Пользователи и история хранятся в PostgreSQL, сессии и `run_token` — в Redis.

В этой ветке реализованы вход/выход, диалоги, история с источниками и ошибками,
JSON/SSE-ответы и MCP `get_current_user`. Модель действий и подтверждение в БД
подготовлены, но HTTP/MCP-инструменты действий и выполнение ещё не подключены.
Полная интеграция с Python пока не подтверждена.

## Требования

- Docker Engine или Docker Desktop с Compose для контейнеров и миграций.
- Go 1.26+ и Make для локального запуска и тестов.
- Python 3.12+ для проверки порога покрытия. Само приложение Python не использует.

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

В этой ветке сервиса `agent` пока нет. Вход и работа с диалогами доступны без него;
при отправке сообщения недоступность агента приводит к `503`.
Полный запуск с Python будет оформлен после объединения с его исправленной версией.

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

## Проверки

```bash
make help
make check
make race
make coverage
make coverage-html
make docker-check
```

`coverage` измеряет покрытие statements по всем Go-пакетам, включая `cmd/api` и
репозитории. Без PostgreSQL интеграционные тесты не входят в этот отчёт.
Порог применяется к общему числу statements, а не к среднему проценту пакетов.
Python/frontend этим отчётом не измеряются.

Локальная проверка 16 ноября 2026: вместе с PostgreSQL-тестами покрыто
948 из 1097 statements (86,42%). Это снимок текущей реализации; актуальный
результат нужно получать повторным запуском после изменений.

После запуска хранилищ, миграций и `port-forwarder`:

```bash
make test-postgres
make coverage-postgres
make coverage-check
```

`coverage-check` проверяет существующий `backend/coverage.out`: нужно строго
больше 80%, без округления перед сравнением. Сначала следует создать свежий отчёт.
Тесты PostgreSQL создают собственные UUID-фикстуры и удаляют их при завершении;
для повторяемых проверок рекомендуется отдельная тестовая база.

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

Workflow [backend.yml](../.github/workflows/backend.yml) выполняет Go-проверки,
race, миграции и тесты на временном PostgreSQL, проверку покрытия и сборку образа.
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

- Полный Go → Python → MCP с настоящими хранилищами ещё требует проверки.
- Для одного диалога разрешён один активный запрос в пределах процесса Go.
  Блокировка не распределена между несколькими экземплярами приложения.
- Подтверждённого потока выполнения бизнес-действия пока нет.
- Пользовательская сессия и `run_token` — разные полномочия; TTL
  `run_token` фиксирован: 180 секунд без продления, с отзывом после обращения.
- Тестовые пароли и корпоративные данные предназначены только для демонстрации.
