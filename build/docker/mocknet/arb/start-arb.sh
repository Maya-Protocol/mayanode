#!/bin/bash
# Start nitro in dev mode
echo "Starting Nitro ARB node in dev mode..."
nitro \
  --dev \
  --http.api net,web3,eth,txpool,debug \
  --http.vhosts=* \
  --http.addr 0.0.0.0 \
  --http.port 8547
