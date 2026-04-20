#!/bin/sh
set -eu

SIGNER_NAME="${SIGNER_NAME:=mayachain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
ZCASH_MASTER_ADDR="${ZCASH_MASTER_ADDR:=tmGn7qKhnpbnwZPsaPt9XXAQz1Q3HAUCrwh}"
BLOCK_TIME="${BLOCK_TIME:=1}"

ZEBRA_HOME="${HOME:-/home/zebra}"
ZEBRA_CACHE_DIR="${ZEBRA_HOME}/.cache/zebra"
ZEBRA_CONFIG="${ZEBRA_HOME}/zebrad.toml"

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

# Zebra 4.x enforces ZIP-271: the NU6.1 activation block must contain a
# coinbase output paying out of the NU6 deferred (lockbox) pool. We feed
# the pool via a NU6 Deferred funding stream on block 3 (the NU6
# activation block) and disburse the accumulated 75 000 000 zatoshi at
# NU6.1 activation (block 4). Without this, zebrad rejects block 4 with
# "missing lockbox disbursements for NU6.1 activation block".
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
ZEBRA_PID=$!

rpc_call() {
  method="$1"
  params="$2"
  curl -s -u "${SIGNER_NAME}:${SIGNER_PASSWD}" \
    -H 'Content-Type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"${method}\",\"params\":${params}}" \
    http://127.0.0.1:18232
}

echo "Waiting for zebrad RPC to be ready..."
while true; do
  if rpc_call "getblockcount" "[]" | grep -q '"result"'; then
    break
  fi
  sleep 2
done

INIT_BLOCKS=1000
echo "Generating initial blocks: ${INIT_BLOCKS}"
while true; do
  if rpc_call "generate" "[${INIT_BLOCKS}]" | grep -q '"result"'; then
    break
  fi
  sleep 2
done

block=$((INIT_BLOCKS + 1))
while true; do
  echo "------------------------------ BLOCK: ${block} ------------------------------"
  rpc_call "generate" "[1]" >/dev/null
  sleep "${BLOCK_TIME}"
  block=$((block + 1))
done

wait "${ZEBRA_PID}"
