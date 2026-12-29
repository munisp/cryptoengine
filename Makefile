SHELL := /bin/sh
GO ?= go
CARGO ?= cargo
PYTHON ?= python3

.PHONY: build core rust-build api-build api risk test rust-test go-test python-test analytics-test validate-assets typecheck pwa-build mobile-export

build: core pwa-build typecheck

core: rust-build api-build

rust-build:
	cd apps/ledger-core && $(CARGO) build --release
	@if [ -n "$$CARGO_TARGET_DIR" ]; then \
		mkdir -p apps/ledger-core/target/release && \
		cp "$$CARGO_TARGET_DIR/release/libledger_core.a" apps/ledger-core/target/release/; \
	fi

api-build: rust-build
	mkdir -p apps/api/bin
	cd apps/api && $(GO) build -o bin/anytime-api ./cmd/api

api: rust-build
	cd apps/api && $(GO) run ./cmd/api

risk:
	cd apps/risk-service && $(PYTHON) -m uvicorn src.main:app --host 0.0.0.0 --port 4100

pwa-build:
	npm run build -w @anytime/contracts
	npm run build -w @anytime/wallet
	npm run build -w @anytime/pwa

typecheck:
	npm run typecheck

test: rust-build rust-test go-test python-test analytics-test validate-assets typecheck

rust-test:
	cd apps/ledger-core && $(CARGO) test

go-test:
	cd apps/api && $(GO) test ./...

python-test:
	cd apps/risk-service && $(PYTHON) -m pytest -q

analytics-test:
	cd apps/analytics-service && PYTHONPATH=src $(PYTHON) -m pytest -q

validate-assets:
	$(PYTHON) scripts/validate_assets.py

mobile-export:
	npm run export -w @anytime/mobile
