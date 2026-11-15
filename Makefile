include .env
export

.PHONY: run migrate-create migrate-up migrate-down migrate-version \
        env-port-forward env-port-close

run: export POSTGRES_HOST := localhost
run: export REDIS_HOST := localhost

run:
	$(MAKE) -C backend run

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
