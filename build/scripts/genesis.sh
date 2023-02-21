#!/bin/sh

set -o pipefail

. "$(dirname "$0")/core.sh"

if [ "$NET" = "mocknet" ] || [ "$NET" = "testnet" ]; then
  echo "Loading unsafe init for mocknet and testnet..."
  . "$(dirname "$0")/core-unsafe.sh"
  . "$(dirname "$0")/testnet/state.sh"
fi

NODES="${NODES:=1}"
SEED="${SEED:=thornode}" # the hostname of the master node
ETH_HOST="${ETH_HOST:=http://ethereum:8545}"
AVAX_HOST="${AVAX_HOST:=http://avalanche:9650}"
THOR_BLOCK_TIME="${THOR_BLOCK_TIME:=5s}"
CHAIN_ID=${CHAIN_ID:=mayachain}

# this is required as it need to run thornode init, otherwise tendermint related command doesn't work
if [ "$SEED" = "$(hostname)" ]; then
  if [ ! -f ~/.thornode/config/priv_validator_key.json ]; then
    init_chain
    # remove the original generate genesis file, as below will init chain again
    rm -rf ~/.thornode/config/genesis.json
  fi
fi

create_thor_user "$SIGNER_NAME" "$SIGNER_PASSWD" "$SIGNER_SEED_PHRASE"

VALIDATOR=$(thornode tendermint show-validator | thornode pubkey --bech cons)
NODE_ADDRESS=$(echo "$SIGNER_PASSWD" | thornode keys show "$SIGNER_NAME" -a --keyring-backend file)
NODE_PUB_KEY=$(echo "$SIGNER_PASSWD" | thornode keys show "$SIGNER_NAME" -p --keyring-backend file | thornode pubkey)
VERSION=$(fetch_version)
ADDRESS=$(NET=$NET pubkey2address -p "$NODE_PUB_KEY" | grep BNB | awk '{print $3}')
echo "Your BNB Address: $ADDRESS"

if [ "$SEED" = "$(hostname)" ]; then
  echo "Setting THORNode as genesis"
  if [ ! -f ~/.thornode/config/genesis.json ]; then
    NODE_IP_ADDRESS=${EXTERNAL_IP:=$(curl -s http://whatismyip.akamai.com)}

    init_chain "$NODE_ADDRESS"
    add_node_account "$NODE_ADDRESS" "$VALIDATOR" "$NODE_PUB_KEY" "$VERSION" "$NODE_ADDRESS" "$NODE_PUB_KEY_ED25519" "$NODE_IP_ADDRESS"

    # disable default bank transfer, and opt to use our own custom one
    disable_bank_send

    # for mocknet, add initial balances
    echo "Using NET $NET"
    if [ "$NET" = "mocknet" ]; then
      echo "Adding pool and lp bonder for first node"
      add_pool "BNB.BNB" 8
      add_lp "BNB.BNB" "$NODE_ADDRESS" "$ADDRESS" 100000000 "$NODE_ADDRESS"

      echo "Setting up accounts"
      # heimdall accounts
      # add_account tmaya1z63f3mzwv3g75az80xwmhrawdqcjpaekkcgpz9 cacao 5000000000000
      # add_account tmaya1wz78qmrkplrdhy37tw0tnvn0tkm5pqd6z6lxzw cacao 25000000000100
      # add_account tmaya18f55frcvknxvcpx2vvpfedvw4l8eutuhkt3sy2 cacao 25000000000100
      # add_account tmaya1xwusttz86hqfuk5z7amcgqsg7vp6g8zhsk2n26 cacao 5090000000000

      # local cluster accounts (2M RUNE)
      add_account tmaya1uuds8pd92qnnq0udw0rpg0szpgcslc9p8gps0z cacao 200000000000000 # cat
      add_account tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt cacao 200000000000000 # dog
      add_account tmaya1qk8c8sfrmfm0tkncs0zxeutc8v5mx3pjjcq6rv cacao 200000000000000 # fox
      add_account tmaya13wrmhnh2qe98rjse30pl7u6jxszjjwl4fd6gwn cacao 200000000000000 # pig

      # local cluster accounts (1/4 of total maya token)
      add_account tmaya1uuds8pd92qnnq0udw0rpg0szpgcslc9p8gps0z maya.maya 25000000000000 # cat
      add_account tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt maya.maya 25000000000000 # dog
      add_account tmaya1qk8c8sfrmfm0tkncs0zxeutc8v5mx3pjjcq6rv maya.maya 25000000000000 # fox
      add_account tmaya13wrmhnh2qe98rjse30pl7u6jxszjjwl4fd6gwn maya.maya 25000000000000 # pig

      reserve 22000000000000000

      # only deploy if CHAIN_ID is mayachain
      if [ "$CHAIN_ID" = "mayachain" ]; then
        # deploy eth contract
        deploy_eth_contract $ETH_HOST

        # deploy avax contract
        deploy_avax_contract $AVAX_HOST
      fi

      # sets hardcoded contract address for Local EVM fork testing
      # set_manual_avax_contract

      # override block time for faster smoke tests
      block_time "$THOR_BLOCK_TIME"
    else
      echo "ETH Contract Address: $CONTRACT"
      set_eth_contract "$CONTRACT"
    fi

    if [ "$NET" = "stagenet" ]; then
      echo "Adding pool and lp bonder for first node"
      add_pool "BNB.BNB" 8
      add_lp "BNB.BNB" "$NODE_ADDRESS" "$ADDRESS" 10000000000000 "$NODE_ADDRESS"

      echo "Setting up accounts"
      # heimdall accounts
      add_account smaya18z343fsdlav47chtkyp0aawqt6sgxsh3ctcu6u cacao 89980000000000000
      add_account smaya18z343fsdlav47chtkyp0aawqt6sgxsh3ctcu6u maya.maya 10000000000000000
      reserve 100000000000000

      # override block time for faster smoke tests
      block_time "$THOR_BLOCK_TIME"
    fi

    if [ "$NET" = "testnet" ]; then
      # mint 1m RUNE to reserve for testnet
      reserve 100000000000000

      # add testnet account and balances
      testnet_add_accounts
    fi

    echo "Genesis content"
    cat ~/.thornode/config/genesis.json
    thornode validate-genesis --trace
  fi
fi

# setup peer connection, typically only used for some mocknet configurations
if [ "$SEED" != "$(hostname)" ]; then
  if [ ! -f ~/.thornode/config/genesis.json ]; then
    echo "Setting THORNode as peer not genesis"

    init_chain "$NODE_ADDRESS"
    fetch_genesis "$SEED"
    NODE_ID=$(fetch_node_id "$SEED")
    echo "NODE ID: $NODE_ID"
    export THOR_TENDERMINT_P2P_PERSISTENT_PEERS="$NODE_ID@$SEED:$PORT_P2P"

    cat ~/.thornode/config/genesis.json
  fi
fi

# render tendermint and cosmos configuration files
thornode render-config

export SIGNER_NAME
export SIGNER_PASSWD
exec "$@"
