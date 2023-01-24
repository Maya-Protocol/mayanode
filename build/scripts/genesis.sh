#!/bin/sh

set -o pipefail

. "$(dirname "$0")/core.sh"
. "$(dirname "$0")/testnet/state.sh"

SIGNER_NAME="${SIGNER_NAME:=thorchain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
NODES="${NODES:=1}"
SEED="${SEED:=thornode}" # the hostname of the master node
ETH_HOST="${ETH_HOST:=http://ethereum:8545}"
THOR_BLOCK_TIME="${THOR_BLOCK_TIME:=5s}"
CHAIN_ID=${CHAIN_ID:=thorchain}

# this is required as it need to run thornode init , otherwise tendermint related commant doesn't work
if [ "$SEED" = "$(hostname)" ]; then
  if [ ! -f ~/.thornode/config/priv_validator_key.json ]; then
    init_chain
    # remove the original generate genesis file , as below will init chain again
    rm -rf ~/.thornode/config/genesis.json
  fi
fi

create_thor_user "$SIGNER_NAME" "$SIGNER_PASSWD" "$SIGNER_SEED_PHRASE"

VALIDATOR=$(thornode tendermint show-validator | thornode pubkey --bech cons)
NODE_ADDRESS=$(printf "%s\n" "$SIGNER_PASSWD" | thornode keys show "$SIGNER_NAME" -a --keyring-backend file)
NODE_PUB_KEY=$(printf "%s\n" "$SIGNER_PASSWD" | thornode keys show "$SIGNER_NAME" -p --keyring-backend file | thornode pubkey)
VERSION=$(fetch_version)
ADDRESS=$(pubkey2address -p "$NODE_PUB_KEY" | grep BNB | awk '{print $3}')
echo "Your BNB Address: $ADDRESS"

mkdir -p /tmp/shared

if [ "$SEED" = "$(hostname)" ]; then
  thornode tendermint show-node-id >/tmp/shared/node.txt
fi

# write node account data to json file in shared directory
echo "$NODE_ADDRESS $VALIDATOR $NODE_PUB_KEY $VERSION $NODE_ADDRESS $NODE_PUB_KEY_ED25519" >"/tmp/shared/node_$NODE_ADDRESS.json"

# wait until THORNode have the correct number of nodes in our directory before continuing
while [ "$(find /tmp/shared -maxdepth 1 -type f -name 'node_*.json' | awk -F/ '{print $NF}' | wc -l | tr -d '[:space:]')" != "$NODES" ]; do
  sleep 1
done

if [ "$SEED" = "$(hostname)" ]; then
  if [ ! -f ~/.thornode/config/genesis.json ]; then
    # get a list of addresses (thor bech32)
    ADDRS=""
    for f in /tmp/shared/node_*.json; do
      ADDRS="$ADDRS,$(awk <"$f" '{print $1}')"
    done
    init_chain "$(echo "$ADDRS" | sed -e 's/^,*//')"

    if [ -n "${VAULT_PUBKEY+x}" ]; then
      PUBKEYS=""
      for f in /tmp/shared/node_*.json; do
        PUBKEYS="$PUBKEYS,$(awk <"$f" '{print $3}')"
      done
      add_vault "$VAULT_PUBKEY" "$(echo "$PUBKEYS" | sed -e 's/^,*//')"
    fi

    NODE_IP_ADDRESS=""
    if [ "$NET" = "mocknet" ]; then
      IP=$(ifconfig eth0 | grep -o -E 'addr:([0-9]{1,3}\.){3}[0-9]{1,3}')
      NODE_IP_ADDRESS=${IP#*addr:}
    else
      NODE_IP_ADDRESS=${EXTERNAL_IP:=$(curl -s http://whatismyip.akamai.com)}
    fi

    EXTERNAL_IP=$NODE_IP_ADDRESS
    echo "This is your ip: $EXTERNAL_IP"

    # add node accounts to genesis file
    for f in /tmp/shared/node_*.json; do
      if [ -n "${VAULT_PUBKEY+x}" ]; then
        add_node_account "$(awk <"$f" '{print $1}')" "$(awk <"$f" '{print $2}')" "$(awk <"$f" '{print $3}')" "$(awk <"$f" '{print $4}')" "$(awk <"$f" '{print $5}')" "$(awk <"$f" '{print $6}')" "$NODE_IP_ADDRESS" "$VAULT_PUBKEY"
      else
        add_node_account "$(awk <"$f" '{print $1}')" "$(awk <"$f" '{print $2}')" "$(awk <"$f" '{print $3}')" "$(awk <"$f" '{print $4}')" "$(awk <"$f" '{print $5}')" "$(awk <"$f" '{print $6}')" "$NODE_IP_ADDRESS"
      fi
    done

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

      # deploy eth contract
      deploy_eth_contract "$ETH_HOST"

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

      # add existing account and balances
      add_exiting_accounts
    fi

    # enable telemetry through prometheus metrics endpoint
    enable_telemetry

    # set the minimum gas to 0 rune
    set_minimum_gas

    # enable internal traffic as well
    enable_internal_traffic

    # use external IP if available
    [ -n "$EXTERNAL_IP" ] && external_address "$EXTERNAL_IP" "$NET"

    echo "Genesis content"
    cat ~/.thornode/config/genesis.json
    thornode validate-genesis --trace --log_level debug
  fi
fi

# setup peer connection
if [ "$SEED" != "$(hostname)" ]; then
  if [ ! -f ~/.thornode/config/genesis.json ]; then
    echo "Setting THORNode as peer not genesis"

    init_chain "$NODE_ADDRESS"
    fetch_genesis "$SEED"
    NODE_ID=$(fetch_node_id "$SEED")
    echo "NODE ID: $NODE_ID"
    peer_list "$NODE_ID" "$SEED"

    cat ~/.thornode/config/genesis.json
  fi
fi

printf "%s\n%s\n" "$SIGNER_NAME" "$SIGNER_PASSWD" | exec "$@"
