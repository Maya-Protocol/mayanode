#!/bin/bash
set -euo pipefail

clear

echo "--- Starting Build, Test, and Setup Process ---"

# --- Configuration ---
ROOT_LIB=$(realpath ../../lib)
DELETE_TARGET="${DELETE_TARGET:-false}"

# --- Step 1: Ensure uniffi-bindgen-go is in PATH ---
echo "INFO: Checking for uniffi-bindgen-go..."
if ! command -v uniffi-bindgen-go &>/dev/null; then
  if [[ -d "$HOME/.cargo/bin" && ":$PATH:" != *":$HOME/.cargo/bin:"* ]]; then
    export PATH="$HOME/.cargo/bin:$PATH"
  fi
  if ! command -v uniffi-bindgen-go &>/dev/null; then
    echo "ERROR: uniffi-bindgen-go command not found." >&2
    exit 1
  fi
fi
echo "INFO: Found uniffi-bindgen-go."

# --- Step 2: Build Rust Library ---
echo "INFO: Building Rust library (cargo build --release)..."

KERNEL_NAME=$(uname)
if [ "$KERNEL_NAME" = "Linux" ]; then
  LIBZEC_FILE="libzec.so"
elif [ "$KERNEL_NAME" = "Darwin" ]; then
  LIBZEC_FILE="libzec.dylib"
else
  echo "Unsupported kernel"
  exit 1
fi

# Avoid importing unnecessary features
if ! cargo build --release --no-default-features; then
  echo "ERROR: Rust build failed." >&2
  exit 1
fi
if [ ! -f "target/release/${LIBZEC_FILE}" ]; then
  echo "ERROR: Compiled Rust library 'target/release/${LIBZEC_FILE}' not found." >&2
  exit 1
fi
echo "INFO: Rust library built successfully."

# --- Step 3: Move Library ---
echo "INFO: Move library to /lib"
rm -f "${ROOT_LIB}/${LIBZEC_FILE}"
cp "target/release/${LIBZEC_FILE}" "${ROOT_LIB}/" || {
  echo "ERROR: Failed to copy library." >&2
  exit 1
}
if [ ! -f "${ROOT_LIB}/${LIBZEC_FILE}" ]; then
  echo "ERROR: can't copy library from 'target/release/${LIBZEC_FILE}' to ${ROOT_LIB}/." >&2
  exit 1
fi
echo "INFO: Library copied."

# --- Step 4: Optionally Delete Target Folder ---
if [ "$DELETE_TARGET" = "true" ]; then
  echo "INFO: Deleting Rust target directory: target"
  rm -rf target
else
  echo "INFO: Keeping Rust target directory."
fi

# Clean specific generated files, leave tests
mkdir -p go/zec
echo "INFO: Cleaning previous bindings (e.g., zec.go, *.c, *.h)..."
rm -f go/zec/zec.go
rm -f go/zec/*.c
rm -f go/zec/*.h

# --- Step 5: Generate Go Bindings ---
echo "INFO: Generating Go bindings..."
if ! uniffi-bindgen-go "src/interface.udl" --out-dir go; then
  echo "ERROR: uniffi-bindgen-go failed." >&2
  exit 1
fi
if [ ! -d go/zec ] || [ ! -f go/zec/zec.go ]; then
  echo "ERROR: Go binding generation failed." >&2
  exit 1
fi
echo "INFO: Go bindings generated successfully."

# --- Step 6: Run Go Tests ---
echo "INFO: Running Go tests..."
LD_LIBRARY_PATH="${ROOT_LIB}" CGO_LDFLAGS="-L${ROOT_LIB} -lzec" go test -v ./go/zec/...

echo "=== Build and Test Complete ==="

exit 0
