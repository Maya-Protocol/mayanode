#!/bin/sh
set -eu

# This script will be executed inside the container
SIGNER_NAME="${SIGNER_NAME:=mayachain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
ZCASH_MASTER_ADDR="${ZCASH_MASTER_ADDR:=tmV1zYhR2xisn6VWdCNKHpeD4S7L1U1nPH6}"

ZEBRA_HOME="${HOME:-/home/zebra}"
ZEBRA_CACHE_DIR="${ZEBRA_HOME}/.cache/zebra"
ZEBRA_CONFIG="${ZEBRA_HOME}/zebrad.toml"
SCRIPT_DIR=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
. "${SCRIPT_DIR}/rpc.sh"

mkdir -p "${ZEBRA_CACHE_DIR}"

cat >"${ZEBRA_CONFIG}" <<EOF
[network]
network = "Regtest"
listen_addr = "0.0.0.0:18233"
cache_dir = "${ZEBRA_CACHE_DIR}"

[network.testnet_parameters.activation_heights]
NU5 = 2
NU6 = 3
"NU6.1" = 4

# See build/docker/mocknet/zec/start-zebra.sh for why these funding
# streams + lockbox disbursements are required on zebra 4.x.
[[network.testnet_parameters.funding_streams]]
[network.testnet_parameters.funding_streams.height_range]
start = 3
end = 4

[[network.testnet_parameters.funding_streams.recipients]]
receiver = "Deferred"
numerator = 12
addresses = []

[[network.testnet_parameters.lockbox_disbursements]]
address = "t26ovBdKAJLtrvBsE2QGF4nqBkEuptuPFZz"
amount = 75000000

[state]
ephemeral = true
cache_dir = "${ZEBRA_CACHE_DIR}"

[rpc]
listen_addr = "0.0.0.0:18232"
enable_cookie_auth = false

[mining]
miner_address = "${ZCASH_MASTER_ADDR}"
EOF

zebrad --config "${ZEBRA_CONFIG}" &

ZC_PID=$!

echo "Waiting for zebrad to start..."
sleep 10

echo "Generating initial blocks..."
INIT_BLOCKS=150
until rpc_call "generate" "[${INIT_BLOCKS}]" | grep -q '"result"'; do
  if ! kill -0 "$ZC_PID" 2>/dev/null; then
    echo "zebrad exited unexpectedly" >&2
    exit 1
  fi
  echo "Waiting for zebrad RPC to be ready..."
  sleep 5
done

echo "Regtest setup complete!"
echo "Test miner address funded:"
echo "  ${ZCASH_MASTER_ADDR}"
echo "RPC available at localhost:18232"

# Keep the container running by waiting for the background zebrad process
wait "${ZC_PID}"
