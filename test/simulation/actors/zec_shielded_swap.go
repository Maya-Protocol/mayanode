package actors

import (
	"errors"
	"fmt"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	openapi "gitlab.com/mayachain/mayanode/openapi/gen"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// ZECShieldedSwapActor
////////////////////////////////////////////////////////////////////////////////////////

type ZECShieldedSwapActor struct {
	ZECShieldedSendActor

	// ZECShieldedSendActor fields:
	//
	// maxFee          uint64          - set in parent.checkParams
	// zecAddressKind  zec.AddressKind - set in NewZECShieldedSwapActor
	// tDestAddr       common.Address  - set in sendSwapFromShielded
	// fromBalance sdk.Uint            - set in acquireUser
	// sendAmount      sdk.Uint        - used in prepareShielded
	// txID            string          - used ad-hoc

	from        common.Asset
	fromAddress common.Address
	to          common.Asset
	toAddress   common.Address
	poolAsset   common.Asset
	toBalance   sdk.Uint

	swapAmount  sdk.Uint
	minExpected sdk.Uint
	maxExpected sdk.Uint
}

func NewZECShieldedSwapActor(from, to common.Asset, zecAddressKind zec.AddressKind) *Actor {
	a := &ZECShieldedSwapActor{
		ZECShieldedSendActor: ZECShieldedSendActor{
			Actor: Actor{
				Name:    fmt.Sprintf("ZEC Shielded Swap (type: %s) %s => %s", zecAddressKind, from, to),
				Ops:     []Op{},
				Timeout: 3 * time.Minute,
			},
			zecAddressKind: zecAddressKind,
		},
		from: from,
		to:   to,
	}

	// verify parameters
	a.Ops = append(a.Ops, a.checkParams)

	// lock an account with from balance
	a.Ops = append(a.Ops, a.acquireUser)

	if a.from.Equals(common.ZECAsset) {
		// if from is ZEC move funds to shielded first
		// then swap from shielded to destination
		a.Ops = append(a.Ops, a.prepareShielded)
	}

	// generate swap quote
	a.Ops = append(a.Ops, a.getQuote)

	// send swap inbound
	a.Ops = append(a.Ops, a.sendSwap)

	// verify the swap within expected range
	a.Ops = append(a.Ops, a.verifyOutbound)

	return &a.Actor
}

////////////////////////////////////////////////////////////////////////////////////////
// Ops
////////////////////////////////////////////////////////////////////////////////////////

func (a *ZECShieldedSwapActor) checkParams(config *OpConfig) OpResult {
	// check base params
	opres := a.ZECShieldedSendActor.checkParams(config)
	if !opres.Continue {
		return opres
	}

	// Exactly one of source or target must be ZEC
	if a.from.Equals(common.ZECAsset) == a.to.Equals(common.ZECAsset) {
		return OpResult{
			Error:    errors.New("exactly one of source or target must be ZEC"),
			Continue: false,
		}
	}

	if a.from.Chain.IsBASEChain() {
		return OpResult{
			Error:    errors.New("swap source cannot be MAYA chain"),
			Continue: false,
		}
	}

	pool, err := mayanode.GetPool(a.from)
	if err != nil {
		return OpResult{
			Error:    fmt.Errorf("fail to get asset from pool asset: %w", err),
			Continue: false,
		}
	}
	a.poolAsset, err = common.NewAsset(pool.Asset)
	if err != nil {
		return OpResult{
			Error:    fmt.Errorf("fail to get pool asset: %w", err),
			Continue: false,
		}
	}
	a.swapAmount = sdk.NewUintFromString(pool.BalanceAsset).QuoUint64(200) // swap 0.5% of `from` pool depth

	return OpResult{
		Continue: true,
	}
}

func (a *ZECShieldedSwapActor) acquireUser(config *OpConfig) OpResult {
	for _, user := range config.UserAccounts {
		// skip users already being used
		if !user.Acquire() {
			continue
		}

		cl := a.Log().With().
			Str("user", user.Name()).
			Stringer("from", a.from).
			Stringer("to", a.to).
			Stringer("type", a.zecAddressKind).
			Logger()
		a.SetLogger(cl)

		if !a.getZecRpcClient(user) {
			a.Log().Warn().Msg("fail to get ZEC RPC Client")
			user.Release()
			continue
		}

		// set acquired account and amounts in state context
		a.account = user

		a.fromBalance = a.getBalance(a.from)

		// skip users that don't have from asset balance
		if a.fromBalance.LT(a.swapAmount) {
			a.Log().Error().Msg("user has insufficient from balance")
			user.Release()
			continue
		}

		// save from and to addresses
		// if 'from' is ZEC, always use transparent address as starting point
		var err error
		a.fromAddress, err = user.GetAddress(a.from.Chain)
		if err != nil {
			a.Log().Error().Err(err).Msg("failed to get 'from' L1 address")
			user.Release()
			continue
		}

		// save 'to' asset original balance for tracking
		a.toBalance = a.getBalance(a.to)

		break
	}

	// continue if we acquired a user
	if a.account != nil {
		a.Log().Info().Msg("acquired user")
		return OpResult{
			Continue: true,
		}
	}

	// remain pending if no user is available
	a.Log().Info().Msg("waiting for user with sufficient balance")
	return OpResult{
		Continue: false,
	}
}

func (a *ZECShieldedSwapActor) getQuote(config *OpConfig) OpResult {
	quote, err := mayanode.GetSwapQuote(a.from, a.to, a.swapAmount)
	if err != nil {
		a.Log().Error().Err(err).Str("amount", a.swapAmount.String()).Msg("failed to get swap quote")
		return OpResult{
			Continue: false,
		}
	}
	if quote.ExpectedAmountOut == "" {
		a.Log().Error().Str("amount", a.swapAmount.String()).Msg("failed to get swap quote")
		return OpResult{
			Continue: false,
		}
	}

	// store expected range to fail if received amount is outside ±10% tolerance
	quoteOut := sdk.NewUintFromString(quote.ExpectedAmountOut)
	tolerance := quoteOut.QuoUint64(10)
	a.minExpected = quoteOut.Sub(tolerance)
	a.maxExpected = quoteOut.Add(tolerance)

	// utxo chains may give excess gas to user
	if a.to.Chain.IsUTXO() {
		a.maxExpected = a.maxExpected.Add(sdk.NewUintFromString(*quote.Fees.Outbound).MulUint64(2))
	}

	return OpResult{
		Continue: true,
	}
}

func (a *ZECShieldedSwapActor) prepareShielded(config *OpConfig) OpResult {
	a.sendAmount = a.swapAmount
	// sendToShielded adds a.maxFee * 3 to the ampount, to cover swap fees
	return a.ZECShieldedSendActor.sendToShielded(config)
}

func (a *ZECShieldedSwapActor) sendSwap(config *OpConfig) OpResult {
	if a.from.Equals(common.ZECAsset) {
		return a.sendSwapFromShielded(config)
	} else {
		a.Log().Error().Msg("swap to shielded ZEC not implemented yet")
		return OpResult{Continue: false}
	}
}

func (a *ZECShieldedSwapActor) sendSwapFromShielded(config *OpConfig) OpResult {
	inboundAddr, _, err := mayanode.GetInboundAddress(a.from.Chain)
	if err != nil {
		a.Log().Error().Err(err).Msg("failed to get inbound address")
		return OpResult{Continue: false}
	}
	a.toAddress, err = a.account.GetAddress(a.to.Chain)
	if err != nil {
		a.Log().Error().Err(err).Msg("failed to get 'to' chain address")
		return OpResult{Continue: false}
	}
	a.tDestAddr = inboundAddr
	memo := fmt.Sprintf("=:%s:%s", a.to, a.toAddress)
	a.memo = &memo

	// send with swap memo from shielded to transparent inbound
	return a.sendFromShieldedToTransparent(config)
}

func (a *ZECShieldedSwapActor) verifyOutbound(config *OpConfig) OpResult {
	var err error
	received := a.getBalance(a.to).Sub(a.toBalance)
	// No L1 outbound for base chain
	if a.to.Chain.IsBASEChain() {
		// check received amount
		if received.LT(a.minExpected) || received.GT(a.maxExpected) {
			a.Log().Info().
				Stringer("received", received).
				Stringer("minExpected", a.minExpected).
				Stringer("maxExpected", a.maxExpected).
				Msg("Waiting for cacao outbound to arrive.")
			// wait for cacao to arrive
			return OpResult{
				Continue: false,
			}
		}
	} else {
		// get swap stages
		var stages openapi.TxStagesResponse
		stages, err = mayanode.GetTxStages(a.txID)
		if err != nil {
			a.Log().Warn().Err(err).Msg("failed to get tx stages")
			return OpResult{
				Continue: false,
			}
		}

		// wait for outbound to be marked complete
		if stages.OutboundSigned == nil || !stages.OutboundSigned.Completed {
			// a.Log().Info().Msg("Waiting for outbound to complete.")
			return OpResult{
				Continue: false,
			}
		}

		// fail if received amount is outside expected range
		if received.LT(a.minExpected) || received.GT(a.maxExpected) {
			err = fmt.Errorf("received amount outside of tolerance")
		}
	}

	a.Log().Info().
		Stringer("received", received).
		Stringer("minExpected", a.minExpected).
		Stringer("maxExpected", a.maxExpected).
		Msg("swap complete")

	// release user
	a.account.Release()

	return OpResult{
		Finish: true,
		Error:  err,
	}
}
