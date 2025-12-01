package actors

import (
	"fmt"
	"time"

	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// ZECSwapToTEXActor
////////////////////////////////////////////////////////////////////////////////////////

type ZECSwapToTEXActor struct {
	SwapActor
}

func NewZECSwapToTEXActor(from common.Asset) *Actor {
	a := &ZECSwapToTEXActor{
		SwapActor: SwapActor{
			Actor: Actor{
				Name:    fmt.Sprintf("Swap %s => ZEC TEX", from),
				Ops:     []Op{},
				Timeout: 3 * time.Minute,
			},
			from: from,
			to:   common.ZECAsset,
		},
	}

	// lock an account with from balance
	a.Ops = append(a.Ops, a.acquireUser)

	// generate swap quote
	a.Ops = append(a.Ops, a.getQuote)

	// send swap inbound
	a.Ops = append(a.Ops, a.sendSwap)

	// verify the swap within expected range
	a.Ops = append(a.Ops, a.verifyOutbound)

	return &a.Actor
}

func (a *ZECSwapToTEXActor) sendSwap(config *OpConfig) OpResult {
	// get inbound address
	inboundAddr, err := mayanode.GetInboundAddress(a.from.Chain)
	if err != nil {
		a.Log().Error().Err(err).Msg("failed to get inbound address")
		return OpResult{
			Continue: false,
		}
	}
	if inboundAddr.Address == nil {
		a.Log().Fatal().Msg("missing inbound address")
	}
	destAddr := common.Address(*inboundAddr.Address)

	// For XRD, we need to use the router address instead of the inbound address
	if a.from.Chain.Equals(common.XRDChain) && inboundAddr.Router != nil {
		destAddr = common.Address(*inboundAddr.Router)
	}

	var toAddress common.Address
	toAddress, err = a.account.GetZECAddress(zec.TEX)
	if err != nil {
		a.Log().Fatal().Err(err).Msg("failed to get L1 address")
	}

	// create tx out
	memo := fmt.Sprintf("=:%s:%s", a.to, toAddress)
	if len(memo) > constants.MaxMemoSize {
		a.Log().Fatal().Msgf("memo exceeds max size %d bytes: %s", constants.MaxMemoSize, memo)
	}
	tx := SimTx{
		Chain:     a.from.Chain,
		ToAddress: destAddr,
		Coin:      common.NewCoin(a.from, a.swapAmount),
		Memo:      memo,
	}

	client := a.account.ChainClients[a.from.Chain]

	// sign transaction
	signed, err := client.SignTx(tx)
	if err != nil {
		a.Log().Error().Err(err).Msg("failed to sign tx")
		return OpResult{
			Continue: false,
		}
	}

	// broadcast transaction
	txid, err := client.BroadcastTx(signed)
	if err != nil {
		a.Log().Error().Err(err).Msg("failed to broadcast tx")
		return OpResult{
			Continue: false,
		}
	}
	a.swapTxID = txid

	a.Log().Info().Str("txid", txid).Msg("broadcasted swap tx")
	return OpResult{
		Continue: true,
	}
}
