.PHONY: run build test fmt vet

run:
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:
	go test ./...

fmt:
	go fmt ./...

vet:
	go vet ./...

.PHONY: fmt-check check race coverage coverage-html coverage-postgres coverage-check

fmt-check:
	@files="$$(gofmt -l .)" || exit 1; \
	if [ -n "$$files" ]; then \
		printf 'Не отформатированы:\n%s\n' "$$files"; \
		exit 1; \
	fi

check: fmt-check vet test

race:
	go test -race ./...

coverage:
	go test -coverpkg=./... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

coverage-html: coverage
	go tool cover -html=coverage.out -o coverage.html

coverage-postgres:
	TEST_POSTGRES_INTEGRATION=1 go test -tags=integration \
		-coverpkg=./... -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

coverage-check:
	python3 scripts/check_coverage.py coverage.out

.PHONY: test-postgres test-mcp-python test-mcp-storage test-http

test-postgres:
	TEST_POSTGRES_INTEGRATION=1 go test \
		-tags=integration \
		./internal/storage/postgres \
		-count=1 -v

test-mcp-python:
	@test -n "$(MCP_PYTHON)" || \
		{ echo "Укажи MCP_PYTHON: путь к Python с mcp==2.3.0"; exit 1; }
	MCP_PYTHON="$(MCP_PYTHON)" go test \
		-tags=integration \
		./internal/mcpserver \
		-run '^TestPythonMCPInterop$$' \
		-count=1 -v

test-http:
	TEST_TECHNICAL_MINIMUM=1 go test \
		-tags=integration ./integration \
		-run '^TestTechnicalMinimumHTTP$$' -count=1 -v

test-mcp-storage:
	@test -n "$(MCP_PYTHON)" || \
		{ echo "Укажи MCP_PYTHON: полный путь к Python окружения agent"; exit 1; }
	TEST_MCP_STORAGE_INTEGRATION=1 MCP_PYTHON="$(MCP_PYTHON)" go test \
		-tags=integration ./internal/mcpserver \
		-run '^TestPythonMCPStorageIntegration$$' -count=1 -v
