#!/bin/sh
set -e

GO_CONTAINER="zebra-regtest-shielded-e2e"
TS_CONTAINER="zebra-regtest-e2e"
SCRIPT_DIR=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
ROOT_DIR=$(CDPATH='' cd -- "${SCRIPT_DIR}/.." && pwd)
. "${ROOT_DIR}/scripts/rpc.sh"
# shellcheck disable=SC2034 # used by rpc_call in scripts/rpc.sh
RPC_CONTAINER="$GO_CONTAINER"

# Check if Node.js e2e container is running and stop it to avoid conflicts
if docker ps | grep -q "$TS_CONTAINER"; then
  echo "Stopping existing Node.js $TS_CONTAINER container..."
  docker stop "$TS_CONTAINER"
  docker rm "$TS_CONTAINER" 2>/dev/null || true
fi

# Check if container is already running and stop it
if docker ps | grep -q "$GO_CONTAINER"; then
  echo "Stopping existing zebra-regtest container..."
  docker stop "$GO_CONTAINER"
fi

# Remove the container if it exists
if docker ps -a | grep -q "$GO_CONTAINER"; then
  echo "Removing existing zebra-regtest container..."
  docker rm "$GO_CONTAINER"
fi

# Start the zebrad container in background
echo "Starting zebrad container..."
docker compose up -d

# Wait for zebrad to be ready
echo "Waiting for zebrad to start in container..."
sleep 15

# Check if zebrad is responding
echo "Testing RPC connection..."
ATTEMPTS=0
MAX_ATTEMPTS=60 # ~5 minutes
while true; do
  if ! docker ps | grep -q "$GO_CONTAINER"; then
    echo "ERROR: Container $GO_CONTAINER is not running. Recent logs:" >&2
    docker logs "$GO_CONTAINER" --tail=200 2>/dev/null || true
    exit 1
  fi
  if rpc_call "getblockcount" "[]" | grep -q '"result"'; then
    echo "zebrad is ready!"
    break
  fi
  ATTEMPTS=$((ATTEMPTS + 1))
  if [ "$ATTEMPTS" -ge "$MAX_ATTEMPTS" ]; then
    echo "ERROR: Timed out waiting for zebrad RPC. Recent logs:" >&2
    docker logs "$GO_CONTAINER" --tail=200 2>/dev/null || true
    exit 1
  fi
  echo "Waiting for zebrad RPC to be ready..."
  sleep 5
done

echo "zebrad regtest container is running and ready!"
echo "RPC available at localhost:18232"
echo ""
echo "Now running integration test..."
echo ""

# Function to cleanup container
cleanup() {
  echo ""
  echo "Stopping $GO_CONTAINER container..."
  docker stop "$GO_CONTAINER" 2>/dev/null || true
  docker rm "$GO_CONTAINER" 2>/dev/null || true
  echo "Container stopped and removed."
}

# Set trap to cleanup on script exit (success or failure)
trap cleanup EXIT

# Run transparent round-trip test before shielded flows
echo "Starting transparent Sapling round-trip test (T->Sapling->T)..."
ZEBRA_INTEGRATION=1 cargo test --features "shielded e2e" test_transparent_sapling_transparent_flow -- --ignored --nocapture
echo "Starting transparent Orchard round-trip test (T->Orchard->T)..."
ZEBRA_INTEGRATION=1 cargo test --features "shielded e2e" test_transparent_orchard_transparent_flow -- --ignored --nocapture

# Run Rust Sapling & Orchard tests:
echo "Starting full Sapling flow test (T->Z->T)..."
ZEBRA_INTEGRATION=1 cargo test --features "shielded e2e" test_full_sapling_integration_with_zebrad -- --ignored --nocapture
echo "Starting full Orchard flow test (T->Z->T)..."
ZEBRA_INTEGRATION=1 cargo test --features "shielded e2e" test_full_orchard_integration_with_zebrad -- --ignored --nocapture
echo "Sapling & Orchard flow tests finished."

echo ""
echo "==== 📍 Now running Go FFI demonstration 📍 ===="
echo ""
echo "Building and running Go FFI test..."
ROOT_LIB=$(realpath ../../../lib)
# Use the freshly built E2E lib from target/release alongside RET in root/lib
E2E_LIBDIR=$(realpath ../target/release)
ZEC_LIB="${E2E_LIBDIR}/libzec.a"
RADIX_LIB="${ROOT_LIB}/libradix_engine_toolkit_uniffi.a"
if [ ! -f "${ZEC_LIB}" ]; then
  echo "ERROR: Missing ZEC static library at ${ZEC_LIB}" >&2
  exit 1
fi
if [ ! -f "${RADIX_LIB}" ]; then
  echo "ERROR: Missing Radix static library at ${RADIX_LIB}" >&2
  exit 1
fi
if [ "$(uname)" = "Darwin" ]; then
  CGO_LDFLAGS="-Wl,-no_warn_duplicate_libraries -Wl,-w ${ZEC_LIB} ${RADIX_LIB}" \
    go run -v -tags mocknet ./e2e_go_example.go
else
  CGO_LDFLAGS="-static-libgcc -static-libstdc++ -Wl,--allow-multiple-definition ${ZEC_LIB} ${RADIX_LIB} -lm -ldl -lpthread" \
    go run -v -tags mocknet ./e2e_go_example.go
fi
echo "Go FFI test finished."
