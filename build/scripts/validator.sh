#!/bin/sh

set -o pipefail

. "$(dirname "$0")/core.sh"

SEEDS="${SEEDS:=none}"        # the hostname of multiple seeds set as tendermint seeds
PEER="${PEER:=none}"          # the hostname of a seed node set as tendermint persistent peer
PEER_API="${PEER_API:=$PEER}" # the hostname of a seed node API if different
SIGNER_NAME="${SIGNER_NAME:=thorchain}"
SIGNER_PASSWD="${SIGNER_PASSWD:=password}"
BINANCE=${BINANCE:=$PEER:26660}
CHAIN_ID=${CHAIN_ID:=thorchain}

if [ ! -f ~/.thornode/config/genesis.json ]; then
  echo "Setting THORNode as Validator node"
  if [ "$PEER" = "none" ] && [ "$SEEDS" = "none" ]; then
    echo "Missing PEER / SEEDS"
    exit 1
  fi

  create_thor_user "$SIGNER_NAME" "$SIGNER_PASSWD" "$SIGNER_SEED_PHRASE"

  NODE_ADDRESS=$(echo "$SIGNER_PASSWD" | thornode keys show "$SIGNER_NAME" -a --keyring-backend file)
  NODE_PUB_KEY=$(echo "$SIGNER_PASSWD" | thornode keys show thorchain --pubkey --keyring-backend=file | thornode pubkey)
  init_chain "$NODE_ADDRESS"

  if [ "$PEER" != "none" ]; then
    fetch_genesis "$PEER"
  fi

  if [ "$SEEDS" != "none" ]; then
    fetch_genesis_from_seeds "$SEEDS"

    # add seeds tendermint config
    seeds_list "$SEEDS" "$CHAIN_ID"
  fi

  # enable telemetry through prometheus metrics endpoint
  enable_telemetry

  # set the minimum gas to 0 rune
  set_minimum_gas

  # enable internal traffic as well
  enable_internal_traffic

  # use external IP if available
  [ -n "$EXTERNAL_IP" ] && external_address "$EXTERNAL_IP" "$NET"

  if [ "$NET" = "mocknet" ]; then
    # create a binance wallet and bond/register
    gen_bnb_address
    ADDRESS=$(cat ~/.bond/address.txt)

    # add liquidity for bond
    until printf "%s\n" "$SIGNER_PASSWD" | thornode tx thorchain deposit 10000000000 cacao "add:BNB.BNB:$ADDRESS" --node tcp://"$PEER":26657 --from "$SIGNER_NAME" --keyring-backend file --chain-id "$CHAIN_ID" --yes --gas 'auto' >log && grep -v 'out of gas' log; do
      sleep 5
    done

    sleep 40 # wait for thorchain to commit a block , otherwise it get the wrong sequence number

    until "$(dirname "$0")/mock/add.sh" binance "$PEER" "$ADDRESS" "$NODE_ADDRESS" 1000000000000 BNB; do
      sleep 5
    done
    sleep 10 # wait for maya to process txin

    # bond our liquidity
    until printf "%s\n" "$SIGNER_PASSWD" | thornode tx thorchain deposit 100000000 cacao "bond:$NODE_ADDRESS" --node tcp://"$PEER":26657 --from "$SIGNER_NAME" --keyring-backend=file --chain-id "$CHAIN_ID" --yes --gas 'auto' >log && grep -v 'out of gas' log; do
      sleep 5
    done
    sleep 10 # wait for thorchain to commit a block , otherwise it get the wrong sequence number

    VALIDATOR=$(thornode tendermint show-validator | thornode pubkey --bech cons)

    # set node keys
    until printf "%s\n" "$SIGNER_PASSWD" | thornode tx thorchain set-node-keys "$NODE_PUB_KEY" "$NODE_PUB_KEY_ED25519" "$VALIDATOR" --node tcp://"$PEER":26657 --from "$SIGNER_NAME" --keyring-backend=file --chain-id "$CHAIN_ID" --yes; do
      sleep 5
    done
    sleep 10 # wait for thorchain to commit a block

    if [ "$NET" = "mocknet" ]; then
      IP=$(ifconfig eth0 | grep -o -E 'addr:([0-9]{1,3}\.){3}[0-9]{1,3}')
      NODE_IP_ADDRESS=${IP#*addr:}
    else
      NODE_IP_ADDRESS=${EXTERNAL_IP:=$(curl -s http://whatismyip.akamai.com)}
    fi

    EXTERNAL_IP=$NODE_IP_ADDRESS
    echo "This is your ip: $EXTERNAL_IP"

    until printf "%s\n" "$SIGNER_PASSWD" | thornode tx thorchain set-ip-address "$NODE_IP_ADDRESS" --node tcp://"$PEER":26657 --from "$SIGNER_NAME" --keyring-backend=file --chain-id "$CHAIN_ID" --yes; do
      sleep 5
    done

    # use external IP if available
    [ -n "$EXTERNAL_IP" ] && external_address "$EXTERNAL_IP" "$NET"

    sleep 10 # wait for thorchain to commit a block
    # set node version
    until printf "%s\n" "$SIGNER_PASSWD" | thornode tx thorchain set-version --node tcp://"$PEER":26657 --from "$SIGNER_NAME" --keyring-backend=file --chain-id "$CHAIN_ID" --yes; do
      sleep 5
    done

  elif [ "$NET" = "testnet" ]; then
    # create a binance wallet
    gen_bnb_address
    ADDRESS=$(cat ~/.bond/address.txt)
  else
    echo "Your THORNode address: $NODE_ADDRESS"
    echo "Send your bond to that address"
  fi

else

  if [ "$SEEDS" != "none" ]; then
    # add seeds tendermint config
    seeds_list "$SEEDS" "$CHAIN_ID"
  fi
fi

export SIGNER_NAME
export SIGNER_PASSWD
exec "$@"
