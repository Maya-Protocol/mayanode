# Makefile for building Zcash static libraries for mayanode
# Only supports static library (.a) builds via UniFFI

# Variables
CARGO = cargo
TARGET = x86_64-unknown-linux-gnu
BUILD_DIR = target/$(TARGET)/release

# Default target - build static libraries for mayanode
.PHONY: all
all: static-lib

# Build static library only (for mayanode integration)
.PHONY: static-lib
static-lib:
	@echo "Building ZEC static library..."
	./build.sh
	@echo "Static library built!"

# NOTE: Node.js support has been removed from the static-libs branch.
# Only static library (.a) builds are supported for mayanode.

# Clean build artifacts
.PHONY: clean
clean:
	@echo "Cleaning build artifacts..."
	$(CARGO) clean
	rm -f ../../lib/libzec.a ../../lib/sim/libzec.a
	rm -f ../../lib/libzec.a.source-hash ../../lib/sim/libzec.a.source-hash
	rm -f ../../lib/libzec.a.symbols ../../lib/sim/libzec.a.symbols
	@echo "Clean complete!"

# Check dependencies
.PHONY: check-deps
check-deps:
	@which $(CARGO) >/dev/null 2>&1 || { echo "Error: cargo is not installed"; exit 1; }
	@echo "Dependencies checked!"

# Run tests
.PHONY: test
test: test-go

.PHONY: test-go
test-go: static-lib
	@echo "Running Go tests..."
	cd go && ./test.sh

# Help
.PHONY: help
help:
	@echo "Zcash Static Library Build Targets"
	@echo "==================================="
	@echo ""
	@echo "Main targets:"
	@echo "  all          - Build static libraries for mayanode (default)"
	@echo "  static-lib   - Build static library (.a) for mayanode"
	@echo "  clean        - Remove all build artifacts"
	@echo "  test         - Run Go binding tests"
	@echo "  test-go      - Run Go binding tests (same as 'test')"
	@echo "  help         - Show this help message"
	@echo ""
	@echo "Dependencies:"
	@echo "  check-deps   - Verify cargo is installed"
	@echo ""
	@echo "Note: This Makefile only supports static library (.a) builds."
	@echo "      Node.js support has been removed from the static-libs branch."
	@echo "      All Go bindings are built via 'make static-lib'."
