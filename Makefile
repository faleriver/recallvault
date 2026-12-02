.PHONY: help proto proto-lint proto-go proto-py gen-openapi dev-deps-up dev-deps-down build-go build-agent test-go lint-go test-py lint-py check-web test-ext check

help:
	@echo "RecallVault Monorepo Targets:"
	@echo "  make proto          - Lint intel.proto and generate Go + Python gRPC stubs"
	@echo "  make gen-openapi    - Generate TypeScript API client schema from proto/openapi/v1/api.yaml"
	@echo "  make dev-deps-up    - Start local Postgres (pgvector) + Valkey for host dev"
	@echo "  make dev-deps-down  - Stop local Postgres + Valkey"
	@echo "  make build-go       - Build static server & recall-agent with CGO_ENABLED=0"
	@echo "  make build-agent    - Cross-compile pure-Go recall-agent (linux/darwin/windows <10MB)"
	@echo "  make test-go        - Run Go race tests + CGO_ENABLED=0 compile verification"
	@echo "  make lint-go        - Run golangci-lint v2 on services/go-core"
	@echo "  make test-py        - Run pytest on services/py-intel"
	@echo "  make lint-py        - Run ruff lint & format check on services/py-intel"
	@echo "  make check-web      - Run Next.js typecheck, eslint, and production build"
	@echo "  make test-ext       - Run Manifest V3 browser extension unit & manifest tests"
	@echo "  make check          - Run proto lint + Go/Python/Web/Extension checks"

proto-lint:
	buf lint

proto-go:
	buf generate

proto-py:
	@mkdir -p services/py-intel/app/gen/intel/v1
	@touch services/py-intel/app/gen/__init__.py \
	       services/py-intel/app/gen/intel/__init__.py \
	       services/py-intel/app/gen/intel/v1/__init__.py
	cd services/py-intel && uv run python -m grpc_tools.protoc \
		-I ../../proto \
		--python_out=app/gen \
		--pyi_out=app/gen \
		--grpc_python_out=app/gen \
		../../proto/intel/v1/intel.proto
	@python3 -c 'import pathlib; p = pathlib.Path("services/py-intel/app/gen/intel/v1/intel_pb2_grpc.py"); s = p.read_text(); p.write_text(s.replace("from intel.v1 import intel_pb2", "from app.gen.intel.v1 import intel_pb2"))'

proto: proto-lint proto-go proto-py

dev-deps-up:
	docker compose -f deploy/docker-compose.dev.yml up -d

dev-deps-down:
	docker compose -f deploy/docker-compose.dev.yml down

build-go:
	cd services/go-core && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/server ./cmd/server
	cd services/go-core && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/recall-agent ./cmd/recall-agent

build-agent:
	cd services/go-core && mkdir -p bin
	cd services/go-core && CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/recall-agent-linux-amd64 ./cmd/recall-agent
	cd services/go-core && CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/recall-agent-darwin-arm64 ./cmd/recall-agent
	cd services/go-core && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/recall-agent-windows-amd64.exe ./cmd/recall-agent
	ls -lh services/go-core/bin/recall-agent-*

test-go:
	cd services/go-core && CGO_ENABLED=0 go test ./...
	cd services/go-core && CGO_ENABLED=1 go test -race -v ./...

lint-go:
	cd services/go-core && golangci-lint run ./...

test-py:
	cd services/py-intel && uv run pytest -v

lint-py:
	cd services/py-intel && uv run ruff check . && uv run ruff format --check .

gen-openapi:
	cd apps/web && pnpm gen:api

check-web:
	cd apps/web && pnpm typecheck && pnpm lint && pnpm test && pnpm build && pnpm check:leaks

test-ext:
	node --test apps/extension/tests/*.test.mjs

check: proto-lint lint-go test-go lint-py test-py check-web test-ext
