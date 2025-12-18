package actors

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/zcash/rpc"
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// ZECSwapToTEXActor
////////////////////////////////////////////////////////////////////////////////////////

type ZECSwapToZECKindActor struct {
	SwapActor
	toKind ZECAddressKindExtended
}

func NewZECSwapToZECKindActor(from common.Asset, toKind ZECAddressKindExtended) *Actor {
	a := &ZECSwapToZECKindActor{
		SwapActor: SwapActor{
			Actor: Actor{
				Name:    fmt.Sprintf("Swap %s => ZEC %s", from, toKind),
				Ops:     []Op{},
				Timeout: 6 * time.Minute,
			},
			from: from,
			to:   common.ZECAsset,
		},
		toKind: toKind,
	}

	a.memoBuilder = a.buildDefaultMemo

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

func (a *ZECSwapToZECKindActor) sendSwap(config *OpConfig) OpResult {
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

	a.toAddress, err = a.getExAddress(a.toKind)
	if err != nil {
		a.Log().Fatal().Err(err).Msgf("failed to get ZEC %s address", a.toKind)
	}

	memo, ok := a.memoBuilder()
	if !ok {
		a.account.Release()
		return OpResult{Finish: true}
	}

	// create tx out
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

func (a *ZECSwapToZECKindActor) verifyOutbound(config *OpConfig) OpResult {
	// use the standard outbound verification for TEX/Transparent swaps
	if a.toKind == types.TEX || a.toKind == types.Transparent {
		return a.SwapActor.verifyOutbound(config)
	}

	// get swap stages
	stages, err := mayanode.GetTxStages(a.swapTxID)
	if err != nil {
		a.Log().Warn().Err(err).Msg("failed to get tx stages")
		return OpResult{
			Continue: false,
		}
	}

	// wait for outbound to be marked complete
	if stages.OutboundSigned == nil || !stages.OutboundSigned.Completed {
		return OpResult{
			Continue: false,
		}
	}

	zecClient := a.getZecRpcClient()
	if zecClient == nil {
		return OpResult{
			Continue: false,
		}
	}

	outTxID, err := a.getOutboundTxID()
	if err != nil {
		a.Log().Warn().Err(err).Msg("failed to fetch outbound tx id")
		return OpResult{
			Continue: false,
		}
	}

	received, err := a.decryptShieldedReceiveAmount(zecClient, outTxID)
	if err != nil {
		if errors.Is(err, errOutboundTxNotMined) {
			return OpResult{
				Continue: false,
			}
		}
		a.Log().Warn().Err(err).Msg("failed to decrypt shielded receive amount")
		return OpResult{
			Continue: false,
		}
	}

	a.Log().Info().
		Stringer("received", received).
		Stringer("minExpected", a.minExpected).
		Stringer("maxExpected", a.maxExpected).
		Msg("swap complete")

	// fail if received amount is outside expected range
	if received.LT(a.minExpected) || received.GT(a.maxExpected) {
		expected := a.expectedOut
		tolerancePctStr := "n/a"
		diffPctStr := "n/a"

		if !expected.IsZero() {
			expectedDec := sdk.NewDecFromBigInt(expected.BigInt())
			tolerancePct := sdk.NewDecFromBigInt(a.tolerance.BigInt()).Quo(expectedDec).MulInt64(100).MustFloat64()
			var diffAbs sdk.Uint
			diffIsNegative := false
			if received.GT(expected) {
				diffAbs = received.Sub(expected)
			} else {
				diffAbs = expected.Sub(received)
				diffIsNegative = true
			}
			diffPct := 0.0
			if !diffAbs.IsZero() {
				diffPct = sdk.NewDecFromBigInt(diffAbs.BigInt()).Quo(expectedDec).MulInt64(100).MustFloat64()
			}
			if diffIsNegative {
				diffPct = -diffPct
			}
			tolerancePctStr = fmt.Sprintf("%.2f", tolerancePct)
			diffPctStr = fmt.Sprintf("%.2f", diffPct)
		}

		err = fmt.Errorf("received amount outside of tolerance: expected within [%s, %s] (±%s%% around %s) but received %s (%s%% deviation)",
			a.minExpected.String(),
			a.maxExpected.String(),
			tolerancePctStr,
			expected.String(),
			received.String(),
			diffPctStr,
		)
	}

	// release user
	a.account.Release()

	return OpResult{
		Finish: true,
		Error:  err,
	}
}

///////////////////////////////////////////////////////////////////////////////
// helpers
///////////////////////////////////////////////////////////////////////////////

func (a *ZECSwapToZECKindActor) getExAddress(kind ZECAddressKindExtended) (common.Address, error) {
	keys := a.account.GetZECKeys()
	switch kind {
	case UAOrchardSapling:
		components := zec.UnifiedAddressComponents{
			Orchard: &keys.ZecAccount.Orchard,
			Sapling: &keys.ZecAccount.Sapling,
		}
		ua, err := zec.BuildUnifiedAddressFromComponents(components, zec.NetworkRegtest)
		return common.Address(ua), err
	case UASaplingOnly:
		components := zec.UnifiedAddressComponents{
			Sapling: &keys.ZecAccount.Sapling,
		}
		ua, err := zec.BuildUnifiedAddressFromComponents(components, zec.NetworkRegtest)
		return common.Address(ua), err
	default:
		return a.account.GetZECAddress(kind.ZecKind())
	}
}

func (a *ZECSwapToZECKindActor) getZecRpcClient() *rpc.ZcashClient {
	if a.account == nil {
		return nil
	}
	client, ok := a.account.ChainClients[common.ZECChain]
	if !ok {
		a.Log().Warn().Msg("account doesn't have ZEC chain client")
		return nil
	}

	zecClient, ok := client.(ZECClient)
	if !ok {
		a.Log().Warn().Msg("utxo client must be ZECClient")
		return nil
	}
	return zecClient.GetZECClient()
}

var errOutboundTxNotMined = errors.New("outbound tx not yet mined")

func (a *ZECSwapToZECKindActor) getOutboundTxID() (string, error) {
	details, err := mayanode.GetTxDetails(a.swapTxID)
	if err != nil {
		return "", err
	}
	for _, tx := range details.GetOutTxs() {
		if tx.GetId() != "" {
			return tx.GetId(), nil
		}
	}
	return "", fmt.Errorf("no outbound tx found for %s", a.swapTxID)
}

func (a *ZECSwapToZECKindActor) decryptShieldedReceiveAmount(zecClient *rpc.ZcashClient, txid string) (sdk.Uint, error) {
	rawBytes, minedHeight, err := a.fetchRawTxBytes(zecClient, txid)
	if err != nil {
		return sdk.ZeroUint(), err
	}

	var total uint64
	total, err = a.sumAllShieldedNotes(a.account.GetZECMnemonic(), zec.NetworkRegtest, rawBytes, minedHeight)
	if err != nil {
		return sdk.ZeroUint(), err
	}
	if total == 0 {
		return sdk.ZeroUint(), fmt.Errorf("no shielded notes decrypted for tx %s", txid)
	}

	return sdk.NewUint(total), nil
}

func (a *ZECSwapToZECKindActor) fetchRawTxBytes(zecClient *rpc.ZcashClient, txid string) ([]byte, uint32, error) {
	verbose, err := zecClient.GetRawTransactionVerbose(txid)
	if err != nil {
		return nil, 0, err
	}
	if verbose.BlockHash == "" {
		return nil, 0, errOutboundTxNotMined
	}
	header, err := zecClient.GetBlockHeader(verbose.BlockHash)
	if err != nil {
		return nil, 0, err
	}
	rawHex, err := zecClient.GetRawTransaction(txid)
	if err != nil {
		return nil, 0, err
	}
	rawBytes, err := hex.DecodeString(rawHex)
	if err != nil {
		return nil, 0, err
	}
	return rawBytes, uint32(header.Height), nil
}

func (a *ZECSwapToZECKindActor) sumSaplingNotes(mnemonic string, network zec.Network, rawBytes []byte, minedHeight uint32) (uint64, error) {
	notes, err := zec.DecryptNotesInTx(mnemonic, network, rawBytes, minedHeight)
	if err != nil {
		if errors.Is(err, zec.ErrZecErrorGenericError) && strings.Contains(err.Error(), "Tx has no sapling bundle") {
			return 0, nil
		}
		return 0, err
	}
	var total uint64
	for _, note := range notes {
		total += note.Value
	}
	return total, nil
}

func (a *ZECSwapToZECKindActor) sumOrchardNotes(mnemonic string, network zec.Network, rawBytes []byte, minedHeight uint32) (uint64, error) {
	notes, err := zec.DecryptOrchardNotesInTx(mnemonic, network, rawBytes, minedHeight)
	if err != nil {
		if errors.Is(err, zec.ErrZecErrorGenericError) && strings.Contains(err.Error(), "Tx has no orchard bundle") {
			return 0, nil
		}
		return 0, err
	}
	var total uint64
	for _, note := range notes {
		total += note.Value
	}
	return total, nil
}

func (a *ZECSwapToZECKindActor) sumAllShieldedNotes(mnemonic string, network zec.Network, rawBytes []byte, minedHeight uint32) (uint64, error) {
	orchardTotal, err := a.sumOrchardNotes(mnemonic, network, rawBytes, minedHeight)
	if err != nil {
		return 0, err
	}

	saplingTotal, err := a.sumSaplingNotes(mnemonic, network, rawBytes, minedHeight)
	if err != nil {
		return 0, err
	}

	return orchardTotal + saplingTotal, nil
}
