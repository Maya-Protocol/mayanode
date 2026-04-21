#!/bin/sh
set -eu

SIGNER_NAME="${SIGNER_NAME:=mayachain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
# Default miner address matches the funded test key/address used in JS tests
ZCASH_MASTER_ADDR="${ZCASH_MASTER_ADDR:=tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW}"

ZEBRA_HOME="${HOME:-/home/zebra}"
ZEBRA_CACHE_DIR="${ZEBRA_HOME}/.cache/zebra"
ZEBRA_CONFIG="${ZEBRA_HOME}/zebrad.toml"
SCRIPT_DIR=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
# Prefer repo-relative scripts/rpc.sh when available (host runs),
# fall back to rpc.sh in the same directory (container volume mount).
if [ -f "${SCRIPT_DIR}/../scripts/rpc.sh" ]; then
  . "${SCRIPT_DIR}/../scripts/rpc.sh"
else
  . "${SCRIPT_DIR}/rpc.sh"
fi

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
ZEBRA_PID=$!

echo "Generating initial blocks..."
INIT_BLOCKS=150
while true; do
  if rpc_call "generate" "[${INIT_BLOCKS}]" | grep -q '"result"'; then
    break
  fi
  sleep 5
done

echo "Test mineraddress funded:"
echo "  ${ZCASH_MASTER_ADDR}"

# With -minetolocalwallet=1, the initial generated blocks credit the local wallet.
# No need for getnewaddress/generatetoaddress; proceed to send funds from the wallet.

# Send funds directly from the mining address to test addresses
echo "Sending funds to test addresses..."

# Send to first test address (tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6)
echo "Sending 5.40 ZEC to tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6..."
FUND_RESP_1=$(rpc_call "sendtoaddress" '["tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6", 5.40]' || echo "")
echo "${FUND_RESP_1}"
if ! printf '%s' "${FUND_RESP_1}" | grep -q '"error":null'; then
  echo "Warning: funding tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6 returned non-success response" >&2
fi

# Send to second test address (tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW)
echo "Sending 1.20 ZEC to tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW..."
FUND_RESP_2=$(rpc_call "sendtoaddress" '["tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW", 1.20]' || echo "")
echo "${FUND_RESP_2}"
if ! printf '%s' "${FUND_RESP_2}" | grep -q '"error":null'; then
  echo "Warning: funding tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW returned non-success response" >&2
fi

# Generate final blocks to confirm transactions
echo "Generating blocks to confirm transactions..."
if ! rpc_call "generate" "[10]" | grep -q '"result"'; then
  echo "Failed to generate confirmation blocks" >&2
  exit 1
fi

echo "Regtest setup complete!"
echo "Test addresses funded:"
echo "  tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6: 5.40 ZEC"
echo "  tmUzzEDRjvE3QC8RBUFD7DTi5LLL4zAEvKW: 1.20 ZEC"

echo "RPC available at localhost:18232"

wait "${ZEBRA_PID}"
