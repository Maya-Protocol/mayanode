package common

import (
	"github.com/rs/zerolog"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"

	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// Deposit L1
////////////////////////////////////////////////////////////////////////////////////////

func DepositL1(log *zerolog.Logger, client LiteChainClient, asset common.Asset, memo string, amount cosmos.Uint) (string, error) {
	// get inbound address
	inboundAddr, err := mayanode.GetInboundAddress(asset.Chain)
	if err != nil {
		log.Error().Err(err).Msg("failed to get inbound address")
		return "", err
	}

	// create tx out
	tx := SimTx{
		Chain:     asset.Chain,
		ToAddress: inboundAddr,
		Coin:      common.NewCoin(asset, amount),
		Memo:      memo,
	}

	// sign transaction
	signed, err := client.SignTx(tx)
	if err != nil {
		log.Error().Err(err).Msg("failed to sign tx")
		return "", err
	}

	// broadcast transaction
	txid, err := client.BroadcastTx(signed)
	if err != nil {
		log.Error().Err(err).Msg("failed to broadcast tx")
	}

	return txid, err
}
