-include .env
export

.DEFAULT_GOAL := help

.PHONY: run seed-demo migrate-create migrate-up migrate-down migrate-version \
        env-port-forward env-port-close

run: export POSTGRES_HOST := localhost
run: export REDIS_HOST := localhost
run: export AGENT_BASE_URL := http://localhost:8000

run: ## Запустить Go локально; нужны хранилища и port-forwarder
	@$(MAKE) -C backend run

seed-demo: migrate-up ## Добавить две тестовые учётки для локального демо
	docker compose exec -T postgres sh -c \
		'psql -v ON_ERROR_STOP=1 -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"' \
		< backend/testdata/demo_users.sql

migrate-create: ## Создать пару файлов миграции
	@[ -n "$(name)" ] || \
		{ echo "Пример: make migrate-create name=create_users"; exit 1; }
	docker compose run --rm --no-deps \
		--user "$$(id -u):$$(id -g)" \
		--entrypoint migrate \
		postgres-migrate \
		create -ext sql -dir /migrations -seq "$(name)"

migrate-up: ## Применить все новые миграции
	docker compose run --rm postgres-migrate up

migrate-down: ## Откатить одну миграцию
	docker compose run --rm postgres-migrate down 1

migrate-version: ## Показать текущую версию схемы
	docker compose run --rm postgres-migrate version

env-port-forward: ## Открыть порты сервисов окружения
	@docker compose up -d port-forwarder

env-port-close: ## Остановить доступ к PostgreSQL и Redis с хоста
	@docker compose stop port-forwarder


.PHONY: backend-build backend-up backend-stop backend-logs docker-check env-down service-up service-logs

docker-check: ## Проверить конфигурацию Compose
	docker compose config --quiet

backend-build: ## Собрать образ Go backend
	docker compose build api

backend-up: ## Применить миграции и запустить Go с хранилищами
	$(MAKE) backend-build
	$(MAKE) migrate-up
	docker compose up -d --wait api

service-up: ## Собрать и запустить приложение с frontend, Go, Python и миграциями
	docker compose build api agent frontend
	$(MAKE) migrate-up
	docker compose up -d --wait api agent frontend

service-logs: ## Смотреть логи frontend, Go и Python
	docker compose logs --follow --tail=100 frontend api agent

backend-stop: ## Остановить только Go backend
	docker compose stop api

env-down: ## Остановить всё окружение, сохранив данные
	docker compose --profile db-access down

backend-logs: ## Смотреть логи Go backend
	docker compose logs --follow --tail=100 api


.PHONY: build test fmt fmt-check vet check race coverage coverage-full coverage-unit coverage-unit-html coverage-html coverage-postgres coverage-check \
        test-postgres test-mcp-python test-mcp-storage test-http test-leave

build: ## Собрать Go-бинарник локально
test: ## Запустить Go-тесты без внешних сервисов
fmt: ## Отформатировать Go-код
fmt-check: ## Проверить форматирование Go-кода
vet: ## Выполнить статические проверки Go
check: ## Проверить форматирование, vet и тесты
race: ## Запустить Go-тесты с детектором гонок
coverage: ## Полное покрытие Go: unit + PostgreSQL/Redis/Python интеграция
coverage-full: ## То же полное покрытие, с проверкой порога >80%
coverage-unit: ## Только unit-тесты, отдельный coverage-unit.out
coverage-unit-html: ## Отдельный HTML-отчёт только для unit-тестов
coverage-html: ## Построить HTML по полному coverage.out без повторного запуска тестов
coverage-postgres: ## Совместимый псевдоним полного покрытия с PostgreSQL/Redis/Python
coverage-check: ## Проверить, что покрытие из coverage.out строго выше 80 процентов
test-postgres: ## Проверить репозитории на настоящем PostgreSQL
test-mcp-python: ## Проверить совместимость Python MCP SDK с Go
test-mcp-storage: ## Проверить Python MCP с настоящими PostgreSQL и Redis
test-leave: ## Проверить полный сценарий Go -> Python -> MCP -> сохранённая заявка
test-http: ## Проверить запущенную связку с двумя тестовыми пользователями

build test fmt fmt-check vet check race coverage coverage-full coverage-unit coverage-unit-html coverage-html coverage-postgres coverage-check \
test-postgres test-mcp-python test-mcp-storage test-http test-leave:
	@$(MAKE) -C backend $@

test-postgres: export POSTGRES_HOST := localhost
test-mcp-storage: export POSTGRES_HOST := localhost
test-mcp-storage: export REDIS_HOST := localhost
test-leave: export POSTGRES_HOST := localhost
test-leave: export REDIS_HOST := localhost
coverage coverage-full coverage-postgres: export POSTGRES_HOST := localhost
coverage coverage-full coverage-postgres: export REDIS_HOST := localhost

## ---- help --------------------------------------------------------------

.PHONY: help

help: ## Показать справку по командам
	@echo "=== ai-buddy: доступные команды ==="
	@echo ""
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
