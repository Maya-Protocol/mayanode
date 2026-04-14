# Makefile for building Zcash static libraries for mayanode
# Only supports static library (.a) builds via UniFFI

# Variables
CARGO = cargo
NPM = npm
TARGET = x86_64-unknown-linux-gnu
BUILD_DIR = target/$(TARGET)/release
JS_DIR = js

# Default target - build static libraries for mayanode
.PHONY: all
all: static-lib

# Build static library only (for mayanode integration)
.PHONY: static-lib
static-lib:
	@echo "Building ZEC static library..."
	./build.sh
	@echo "Static library built!"

# JS targets
.PHONY: js-install
js-install:
	@echo "Installing JS dependencies..."
	cd $(JS_DIR) && $(NPM) install

.PHONY: js-build
js-build: js-install
	@echo "Building JS library..."
	cd $(JS_DIR) && $(NPM) run build
	@echo "JS library built!"

.PHONY: js-lint
js-lint: js-install
	@echo "Linting JS..."
	cd $(JS_DIR) && $(NPM) run lint

# Clean build artifacts
.PHONY: clean
clean:
	@echo "Cleaning build artifacts..."
	$(CARGO) clean
	rm -f ../../lib/libzec.a ../../lib/sim/libzec.a
	rm -f ../../lib/libzec.a.source-hash ../../lib/sim/libzec.a.source-hash
	rm -f ../../lib/libzec.a.symbols ../../lib/sim/libzec.a.symbols
	rm -rf $(JS_DIR)/dist $(JS_DIR)/node_modules
	@echo "Clean complete!"

# Check dependencies
.PHONY: check-deps
check-deps:
	@which $(CARGO) >/dev/null 2>&1 || { echo "Error: cargo is not installed"; exit 1; }
	@which $(NPM) >/dev/null 2>&1 || { echo "Error: npm is not installed"; exit 1; }
	@echo "Dependencies checked!"

# Run tests
.PHONY: test
test: test-go test-js-unit

.PHONY: test-go
test-go: static-lib
	@echo "Running Go tests..."
	cd go && ./test.sh

.PHONY: test-js-unit
test-js-unit: js-install
	@echo "Running JS unit tests..."
	cd $(JS_DIR) && $(NPM) run test:unit

.PHONY: test-js-integration
test-js-integration: js-install
	@echo "Running JS integration tests..."
	cd $(JS_DIR) && $(NPM) run test:integration

.PHONY: test-js-e2e
test-js-e2e: js-install
	@cd $(JS_DIR) && bash -lc ' \
		set -euo pipefail; \
		trap "npm run regtest:down || true" EXIT; \
		echo "Starting regtest network..."; \
		npm run regtest:up; \
		echo "Waiting for regtest network to be ready..."; \
		npm run regtest:wait; \
		echo "Running JS e2e tests..."; \
		npm run test:e2e; \
	'

.PHONY: test-js
test-js: test-js-unit test-js-integration

# Help
.PHONY: help
help:
	@echo "Zcash Build Targets"
	@echo "==================="
	@echo ""
	@echo "Main targets:"
	@echo "  all                - Build static libraries for mayanode (default)"
	@echo "  static-lib         - Build static library (.a) for mayanode"
	@echo "  clean              - Remove all build artifacts"
	@echo "  test               - Run Go and JS unit tests"
	@echo "  help               - Show this help message"
	@echo ""
	@echo "JS targets:"
	@echo "  js-install         - Install JS dependencies"
	@echo "  js-build           - Build JS library"
	@echo "  js-lint            - Lint JS code"
	@echo ""
	@echo "Test targets:"
	@echo "  test-go            - Run Go binding tests"
	@echo "  test-js            - Run JS unit + integration tests"
	@echo "  test-js-unit       - Run JS unit tests only"
	@echo "  test-js-integration - Run JS integration tests"
	@echo "  test-js-e2e        - Run JS e2e tests (requires regtest)"
	@echo ""
	@echo "Dependencies:"
	@echo "  check-deps         - Verify cargo and npm are installed"
