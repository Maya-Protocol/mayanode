#!/bin/sh
set -eu

SIGNER_NAME="${SIGNER_NAME:=mayachain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
ZCASH_MASTER_ADDR="${ZCASH_MASTER_ADDR:=tmP9jLgTnhDdKdWJCm4BT2t6acGnxqP14yU}"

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
ZEBRA_PID=$!

echo "Generating initial blocks..."
INIT_BLOCKS=150
while true; do
  if rpc_call "generate" "[${INIT_BLOCKS}]" | grep -q '"result"'; then
    break
  fi
  sleep 5
done

echo "Regtest setup complete!"
echo "Test mineraddress funded:"
echo "  ${ZCASH_MASTER_ADDR}"
echo "RPC available at localhost:18232"

wait "${ZEBRA_PID}"
