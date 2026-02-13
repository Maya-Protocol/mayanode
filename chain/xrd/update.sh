#!/bin/bash
# Radix Engine Toolkit Update Script
# Updates the Radix toolkit to a new version, builds static library, and generates Go bindings
#
# Usage: ./update.sh [VERSION]
#   VERSION defaults to v2.0.1 if not specified
#
# Prerequisites:
#   - Rust toolchain (cargo)
#   - uniffi-bindgen-go: cargo install uniffi-bindgen-go --git https://github.com/NordSecurity/uniffi-bindgen-go --tag v0.4.0+v0.28.3

set -euo pipefail

VERSION="${1:-v2.0.1}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
LIB_DIR="$REPO_ROOT/lib"
BINDINGS_DIR="$SCRIPT_DIR/radix-engine-toolkit-go/radix_engine_toolkit_uniffi"
TMP_DIR=$(mktemp -d)

cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

echo "=== Radix Engine Toolkit Update Script ==="
echo "Version: $VERSION"
echo "Output: $LIB_DIR/libradix_engine_toolkit_uniffi.a"
echo ""

# Validate version format (e.g. v2.0.1)
if [[ ! $VERSION =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "ERROR: Invalid version format '$VERSION'. Expected vMAJOR.MINOR.PATCH (e.g. v2.0.1)." >&2
  exit 1
fi

# Check prerequisites
if ! command -v cargo &>/dev/null; then
  echo "ERROR: cargo not found. Please install Rust toolchain."
  exit 1
fi

if ! command -v uniffi-bindgen-go &>/dev/null; then
  echo "ERROR: uniffi-bindgen-go not found."
  echo "Install with: cargo install uniffi-bindgen-go --git https://github.com/NordSecurity/uniffi-bindgen-go --tag v0.4.0+v0.28.3"
  exit 1
fi

# 1. Clone upstream Rust source
echo "[1/5] Cloning radix-engine-toolkit $VERSION..."
if ! git clone --depth 1 --branch "$VERSION" \
  https://github.com/radixdlt/radix-engine-toolkit.git \
  "$TMP_DIR/radix-engine-toolkit"; then
  echo "ERROR: Failed to clone radix-engine-toolkit with tag '$VERSION'." >&2
  echo "ERROR: Verify the tag exists and the version format is correct." >&2
  exit 1
fi

# 2. Patch Cargo.toml to add staticlib crate type
echo "[2/5] Patching Cargo.toml for static library..."
CARGO_TOML="$TMP_DIR/radix-engine-toolkit/crates/radix-engine-toolkit-uniffi/Cargo.toml"
if grep -q 'crate-type = \["cdylib"\]' "$CARGO_TOML"; then
  sed -i 's/crate-type = \["cdylib"\]/crate-type = ["cdylib", "staticlib"]/' "$CARGO_TOML"
elif ! grep -q 'staticlib' "$CARGO_TOML"; then
  # Add staticlib if not present
  sed -i '/\[lib\]/a crate-type = ["cdylib", "staticlib"]' "$CARGO_TOML"
fi
echo "   Patched: $CARGO_TOML"

# 3. Build static library
echo "[3/5] Building static library (this may take a few minutes)..."
cd "$TMP_DIR/radix-engine-toolkit"
RUSTFLAGS="-C prefer-dynamic=no" cargo build --release -p radix-engine-toolkit-uniffi

mkdir -p "$LIB_DIR"
cp target/release/libradix_engine_toolkit_uniffi.a "$LIB_DIR/"
echo "   Built: $LIB_DIR/libradix_engine_toolkit_uniffi.a ($(du -h "$LIB_DIR/libradix_engine_toolkit_uniffi.a" | cut -f1))"

# 4. Generate Go bindings
echo "[4/5] Generating Go bindings with uniffi-bindgen-go..."
UDL_FILE="$TMP_DIR/radix-engine-toolkit/crates/radix-engine-toolkit-uniffi/src/radix_engine_toolkit_uniffi.udl"

mkdir -p "$BINDINGS_DIR"
if [ ! -f "$UDL_FILE" ]; then
  echo "ERROR: UDL file not found at $UDL_FILE" >&2
  exit 1
fi
uniffi-bindgen-go "$UDL_FILE" --out-dir "$SCRIPT_DIR/radix-engine-toolkit-go/"

# 5. Apply Go 1.23+ compatibility fixes
echo "[5/5] Applying Go 1.23+ compatibility patches..."

GO_FILE="$BINDINGS_DIR/radix_engine_toolkit_uniffi.go"
if [ ! -f "$GO_FILE" ]; then
  echo "ERROR: Go bindings not found at $GO_FILE. uniffi-bindgen-go may have failed." >&2
  exit 1
fi

# Backup original
cp "$GO_FILE" "$GO_FILE.orig"

expect_line() {
  local desc="$1"
  local line="$2"
  if ! grep -Fxq "$line" "$GO_FILE"; then
    echo "ERROR: Expected line not found (${desc})." >&2
    exit 1
  fi
}

expect_substr() {
  local desc="$1"
  local substr="$2"
  if ! grep -Fq "$substr" "$GO_FILE"; then
    echo "ERROR: Expected content not found (${desc})." >&2
    exit 1
  fi
}

# Fix 1: Change RustBuffer type alias to type definition
# FROM: type RustBuffer = C.RustBuffer
# TO:   type RustBuffer C.RustBuffer
expect_line "RustBuffer type alias" "type RustBuffer = C.RustBuffer"
sed -i 's/^type RustBuffer = C\.RustBuffer$/type RustBuffer C.RustBuffer/' "$GO_FILE"
expect_line "RustBuffer type definition" "type RustBuffer C.RustBuffer"

# Fix 2: Add conversion helpers after the RustBuffer type definition
# Find the line with "type RustBuffer C.RustBuffer" and add helpers after it
sed -i '/^type RustBuffer C\.RustBuffer$/a\
\
// Go 1.23+ compatible conversion helpers for RustBuffer ↔ C.RustBuffer\
func (rb RustBuffer) toC() C.RustBuffer {\
	return *(*C.RustBuffer)(unsafe.Pointer(\&rb))\
}\
\
func rustBufferFromC(cb C.RustBuffer) RustBuffer {\
	return *(*RustBuffer)(unsafe.Pointer(\&cb))\
}' "$GO_FILE"
expect_substr "RustBuffer toC helper" "func (rb RustBuffer) toC() C.RustBuffer {"
expect_substr "rustBufferFromC helper" "func rustBufferFromC(cb C.RustBuffer) RustBuffer {"

# Fix 3: Change BufLowerer interface to return C.RustBuffer
expect_substr "BufLowerer RustBuffer signature" "Lower(value GoType) RustBuffer"
sed -i 's/Lower(value GoType) RustBuffer/Lower(value GoType) C.RustBuffer/' "$GO_FILE"
expect_substr "BufLowerer C.RustBuffer signature" "Lower(value GoType) C.RustBuffer"

# Fix 4: Change LowerIntoRustBuffer return type
expect_substr "LowerIntoRustBuffer RustBuffer signature" "func LowerIntoRustBuffer[GoType any](bufWriter BufWriter[GoType], value GoType) RustBuffer"
sed -i 's/func LowerIntoRustBuffer\[GoType any\](bufWriter BufWriter\[GoType\], value GoType) RustBuffer/func LowerIntoRustBuffer[GoType any](bufWriter BufWriter[GoType], value GoType) C.RustBuffer/' "$GO_FILE"
expect_substr "LowerIntoRustBuffer C.RustBuffer signature" "func LowerIntoRustBuffer[GoType any](bufWriter BufWriter[GoType], value GoType) C.RustBuffer"

# Fix 5: Change bytesToRustBuffer and stringToRustBuffer return types
expect_substr "bytesToRustBuffer RustBuffer signature" "func bytesToRustBuffer(b []byte) RustBuffer"
sed -i 's/func bytesToRustBuffer(b \[\]byte) RustBuffer/func bytesToRustBuffer(b []byte) C.RustBuffer/' "$GO_FILE"
expect_substr "stringToRustBuffer RustBuffer signature" "func stringToRustBuffer(str string) RustBuffer"
sed -i 's/func stringToRustBuffer(str string) RustBuffer/func stringToRustBuffer(str string) C.RustBuffer/' "$GO_FILE"
expect_substr "bytesToRustBuffer C.RustBuffer signature" "func bytesToRustBuffer(b []byte) C.RustBuffer"
expect_substr "stringToRustBuffer C.RustBuffer signature" "func stringToRustBuffer(str string) C.RustBuffer"

# Fix 6: Fix RustBuffer{} to C.RustBuffer{} in bytesToRustBuffer
expect_substr "RustBuffer literal return" "return RustBuffer{}"
sed -i 's/return RustBuffer{}/return C.RustBuffer{}/' "$GO_FILE"
expect_substr "C.RustBuffer literal return" "return C.RustBuffer{}"

# Fix 7: Change all Lower() method signatures to return C.RustBuffer
# This is done via Python for complex multi-line patterns
python3 - "$GO_FILE" <<'PYTHON_SCRIPT'
import re
import sys

go_file = sys.argv[1]

with open(go_file, "r") as f:
    content = f.read()

# Pattern to find: func (FfiConverterXXX) Lower(value XXX) RustBuffer {
# Replace with: func (FfiConverterXXX) Lower(value XXX) C.RustBuffer {
pattern = r'(func \([^)]+\) Lower\([^)]+\)) RustBuffer \{'
replacement = r'\1 C.RustBuffer {'
content, count1 = re.subn(pattern, replacement, content)

# Fix rustCall return types and wrap with rustBufferFromC for Lift calls
# Pattern: .Lift(rustCall(func(_uniffiStatus *C.RustCallStatus) RustBufferI {
# Replace: .Lift(rustBufferFromC(rustCall(func(_uniffiStatus *C.RustCallStatus) C.RustBuffer {
pattern = r'\.Lift\(rustCall\(func\(_uniffiStatus \*C\.RustCallStatus\) RustBufferI \{'
replacement = r'.Lift(rustBufferFromC(rustCall(func(_uniffiStatus *C.RustCallStatus) C.RustBuffer {'
content, count2 = re.subn(pattern, replacement, content)

# Close the extra parenthesis for rustBufferFromC
# Pattern: }, _uniffiStatus)\n\t}))  (end of Lift block)
pattern = r'_uniffiStatus\)\n(\t*)\}\)\)'
replacement = r'_uniffiStatus)\n\1})))'
content, count3 = re.subn(pattern, replacement, content)

if count1 == 0:
    print("ERROR: No Lower(...) RustBuffer signatures found to patch.", file=sys.stderr)
    sys.exit(1)
if count2 == 0:
    print("ERROR: No rustCall Lift(...) RustBufferI signatures found to patch.", file=sys.stderr)
    sys.exit(1)
if count3 == 0:
    print("ERROR: No rustCall Lift(...) closing parentheses found to patch.", file=sys.stderr)
    sys.exit(1)

with open(go_file, "w") as f:
    f.write(content)
PYTHON_SCRIPT

# Fix 8: Fix callback interface drop method to return C.RustBuffer
expect_substr "Callback drop RustBuffer signature" "func (c *FfiConverterCallbackInterface[CallbackInterface]) drop(handle uint64) RustBuffer"
sed -i 's/func (c \*FfiConverterCallbackInterface\[CallbackInterface\]) drop(handle uint64) RustBuffer/func (c *FfiConverterCallbackInterface[CallbackInterface]) drop(handle uint64) C.RustBuffer/' "$GO_FILE"
expect_substr "Callback drop C.RustBuffer signature" "func (c *FfiConverterCallbackInterface[CallbackInterface]) drop(handle uint64) C.RustBuffer"

# Fix 9: Fix HashableBytes Lower method (special case)
expect_substr "HashableBytes Lower RustBuffer signature" "func (FfiConverterTypeHashableBytes) Lower(value HashableBytes) RustBuffer"
sed -i 's/func (FfiConverterTypeHashableBytes) Lower(value HashableBytes) RustBuffer/func (FfiConverterTypeHashableBytes) Lower(value HashableBytes) RustBufferI/' "$GO_FILE"
expect_substr "HashableBytes Lower RustBufferI signature" "func (FfiConverterTypeHashableBytes) Lower(value HashableBytes) RustBufferI"

echo "   Applied Go 1.23+ compatibility fixes"

# Optional: verify bindings compile
if [ "${VERIFY_BINDINGS:-0}" = "1" ]; then
  if ! command -v go &>/dev/null; then
    echo "ERROR: go not found; cannot verify bindings." >&2
    exit 1
  fi
  echo "INFO: Verifying Go bindings compile..."
  (cd "$SCRIPT_DIR/radix-engine-toolkit-go" && go build ./...) || {
    echo "ERROR: Go bindings failed to compile." >&2
    exit 1
  }
fi

echo ""
echo "=== Update Complete ==="
echo ""
echo "Next steps:"
echo "  1. cd $REPO_ROOT"
echo "  2. make build   # Verify compilation"
echo "  3. make test    # Run tests"
echo "  4. git add -A && git commit -m 'Update Radix toolkit to $VERSION'"
