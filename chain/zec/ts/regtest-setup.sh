#!/bin/sh
set -eu

zcashd \
  -regtest=1 \
  -txindex \
  -nuparams=c8e71055:1 \
  -minetolocalwallet=1 \
  -experimentalfeatures=1 \
  -lightwalletd=1 \
  -rpcallowip=0.0.0.0/0 \
  -rpcbind=0.0.0.0 \
  -rpcbind="$(hostname)" &

echo "Generating initial blocks..."
# give time to zcashd to start
INIT_BLOCKS=150
while true; do
  zcash-cli -regtest generate "$INIT_BLOCKS" && break
  sleep 5
done

# With -minetolocalwallet=1, the initial generated blocks credit the local wallet.
# No need for getnewaddress/generatetoaddress; proceed to send funds from the wallet.

# Send funds directly from the mining address to test addresses
echo "Sending funds to test addresses..."

# Send to first test address (tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6)
echo "Sending 5.40 ZEC to tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6..."
zcash-cli -regtest -rpcport=18232 sendtoaddress "tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6" 5.40

# Send to second test address (tmP9jLgTnhDdKdWJCm4BT2t6acGnxqP14yU)
echo "Sending 1.20 ZEC to tmP9jLgTnhDdKdWJCm4BT2t6acGnxqP14yU..."
zcash-cli -regtest -rpcport=18232 sendtoaddress "tmP9jLgTnhDdKdWJCm4BT2t6acGnxqP14yU" 1.20

# Generate final blocks to confirm transactions
echo "Generating blocks to confirm transactions..."
zcash-cli -regtest -rpcport=18232 generate 10

echo "Regtest setup complete!"
echo "Test addresses funded:"
echo "  tmGys6dBuEGjch5LFnhdo5gpSa7jiNRWse6: 5.40 ZEC"
echo "  tmP9jLgTnhDdKdWJCm4BT2t6acGnxqP14yU: 1.20 ZEC"
echo "RPC available at localhost:18232"

# Keep the container running by waiting for the background zcashd process
wait
