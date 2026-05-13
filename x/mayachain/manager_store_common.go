// trunk-ignore-all(golangci-lint/unused): some functions may be unused currently but may be used in future
package mayachain

import (
	"crypto/sha256"
	"fmt"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

// removeTransactions is a method used to remove a tx out item in the queue
func removeTransactions(ctx cosmos.Context, mgr Manager, hashes ...string) {
	for _, txID := range hashes {
		inTxID, err := common.NewTxID(txID)
		if err != nil {
			ctx.Logger().Error("fail to parse tx id", "error", err, "tx_id", inTxID)
			continue
		}
		voter, err := mgr.Keeper().GetObservedTxInVoter(ctx, inTxID)
		if err != nil {
			ctx.Logger().Error("fail to get observed tx voter", "error", err)
			continue
		}
		// all outbound action get removed
		voter.Actions = []TxOutItem{}
		if voter.Tx.IsEmpty() {
			continue
		}
		voter.Tx.SetDone(common.BlankTxID, 0)
		// set the tx outbound with a blank txid will mark it as down , and will be skipped in the reschedule logic
		for idx := range voter.Txs {
			voter.Txs[idx].SetDone(common.BlankTxID, 0)
		}
		mgr.Keeper().SetObservedTxInVoter(ctx, voter)
	}
}

// nolint
type adhocRefundTx struct {
	inboundHash string
	toAddr      string
	amount      uint64
	asset       string
}

// refundTransactions is design to use store migration to refund adhoc transactions
// nolint
func refundTransactions(ctx cosmos.Context, mgr *Mgrs, pubKey string, adhocRefundTxes ...adhocRefundTx) {
	asgardPubKey, err := common.NewPubKey(pubKey)
	if err != nil {
		ctx.Logger().Error("fail to parse pub key", "error", err, "pubkey", pubKey)
		return
	}
	for _, item := range adhocRefundTxes {
		hash, err := common.NewTxID(item.inboundHash)
		if err != nil {
			ctx.Logger().Error("fail to parse hash", "hash", item.inboundHash, "error", err)
			continue
		}
		addr, err := common.NewAddress(item.toAddr, mgr.Keeper().GetVersion())
		if err != nil {
			ctx.Logger().Error("fail to parse address", "address", item.toAddr, "error", err)
			continue
		}
		asset, err := common.NewAsset(item.asset)
		if err != nil {
			ctx.Logger().Error("fail to parse asset", "asset", item.asset, "error", err)
			continue
		}
		coin := common.NewCoin(asset, cosmos.NewUint(item.amount))
		maxGas, err := mgr.GasMgr().GetMaxGas(ctx, coin.Asset.GetChain())
		if err != nil {
			ctx.Logger().Error("fail to get max gas", "error", err)
			continue
		}
		toi := TxOutItem{
			Chain:       coin.Asset.GetChain(),
			InHash:      hash,
			ToAddress:   addr,
			Coin:        coin,
			Memo:        NewRefundMemo(hash).String(),
			MaxGas:      common.Gas{maxGas},
			GasRate:     int64(mgr.GasMgr().GetGasRate(ctx, coin.Asset.GetChain()).Uint64()),
			VaultPubKey: asgardPubKey,
		}

		voter, err := mgr.Keeper().GetObservedTxInVoter(ctx, toi.InHash)
		if err != nil {
			ctx.Logger().Error("fail to get observe tx in voter", "error", err)
			continue
		}
		voter.OutboundHeight = ctx.BlockHeight()
		voter.Actions = append(voter.Actions, toi)
		mgr.Keeper().SetObservedTxInVoter(ctx, voter)

		if err := mgr.TxOutStore().UnSafeAddTxOutItem(ctx, mgr, toi, ctx.BlockHeight()); err != nil {
			ctx.Logger().Error("fail to send manual refund", "address", item.toAddr, "error", err)
		}
	}
}

// nolint
type adhocRefundTxV118 struct {
	inboundHash common.TxID
	toAddr      common.Address
	amount      cosmos.Uint
	asset       common.Asset
}

// refundTransactionsV118 is design to use store migration to refund adhoc transactions
// nolint
func refundTransactionsV118(ctx cosmos.Context, mgr *Mgrs, pubKey string, adhocRefundTxes ...adhocRefundTxV118) {
	asgardPubKey, err := common.NewPubKey(pubKey)
	if err != nil {
		ctx.Logger().Error("fail to parse pub key", "error", err, "pubkey", pubKey)
		return
	}
	for _, item := range adhocRefundTxes {
		coin := common.NewCoin(item.asset, item.amount)
		maxGas, err := mgr.GasMgr().GetMaxGas(ctx, coin.Asset.GetChain())
		if err != nil {
			ctx.Logger().Error("fail to get max gas", "error", err)
			continue
		}
		toi := TxOutItem{
			Chain:       coin.Asset.GetChain(),
			InHash:      item.inboundHash,
			ToAddress:   item.toAddr,
			Coin:        coin,
			Memo:        NewOutboundMemo(item.inboundHash).String(),
			MaxGas:      common.Gas{maxGas},
			GasRate:     int64(mgr.GasMgr().GetGasRate(ctx, coin.Asset.GetChain()).Uint64()),
			VaultPubKey: asgardPubKey,
		}

		voter, err := mgr.Keeper().GetObservedTxInVoter(ctx, toi.InHash)
		if err != nil {
			ctx.Logger().Error("fail to get observe tx in voter", "error", err)
			continue
		}
		voter.OutboundHeight = ctx.BlockHeight()
		voter.Actions = append(voter.Actions, toi)
		mgr.Keeper().SetObservedTxInVoter(ctx, voter)

		if err := mgr.TxOutStore().UnSafeAddTxOutItem(ctx, mgr, toi, ctx.BlockHeight()); err != nil {
			ctx.Logger().Error("fail to send manual refund", "address", item.toAddr, "error", err)
		}
	}
}

// When an ObservedTxInVoter has dangling Actions items swallowed by the vaults, requeue them.
func requeueDanglingActions(ctx cosmos.Context, mgr *Mgrs, txIDs []common.TxID) {
	// Select the least secure ActiveVault Asgard for all outbounds.
	// Even if it fails (as in if the version changed upon the keygens-complete block of a churn),
	// updating the voter's FinalisedHeight allows another MaxOutboundAttempts for LackSigning vault selection.
	activeAsgards, err := mgr.Keeper().GetAsgardVaultsByStatus(ctx, ActiveVault)
	if err != nil || len(activeAsgards) == 0 {
		ctx.Logger().Error("fail to get active asgard vaults", "error", err)
		return
	}
	if len(activeAsgards) > 1 {
		signingTransactionPeriod := mgr.GetConstants().GetInt64Value(constants.SigningTransactionPeriod)
		activeAsgards = mgr.Keeper().SortBySecurity(ctx, activeAsgards, signingTransactionPeriod)
	}
	vaultPubKey := activeAsgards[0].PubKey

	for _, txID := range txIDs {
		voter, err := mgr.Keeper().GetObservedTxInVoter(ctx, txID)
		if err != nil {
			ctx.Logger().Error("fail to get observed tx voter", "error", err)
			continue
		}

		if len(voter.OutTxs) >= len(voter.Actions) {
			log := fmt.Sprintf("(%d) OutTxs present for (%s), despite expecting fewer than the (%d) Actions.", len(voter.OutTxs), txID.String(), len(voter.Actions))
			ctx.Logger().Info(log)
			continue
		}

		var indices []int
		for i := range voter.Actions {
			if isActionsItemDangling(voter, i) {
				indices = append(indices, i)
			}
		}
		if len(indices) == 0 {
			log := fmt.Sprintf("No dangling Actions item found for (%s).", txID.String())
			ctx.Logger().Info(log)
			continue
		}

		if len(voter.Actions)-len(voter.OutTxs) != len(indices) {
			log := fmt.Sprintf("(%d) Actions and (%d) OutTxs present for (%s), yet there appeared to be (%d) dangling Actions.", len(voter.Actions), len(voter.OutTxs), txID.String(), len(indices))
			ctx.Logger().Debug(log)
			continue
		}

		// Update the voter's FinalisedHeight to give another MaxOutboundAttempts.
		voter.FinalisedHeight = ctx.BlockHeight()
		voter.OutboundHeight = ctx.BlockHeight()

		for _, index := range indices {
			// Use a pointer to update the voter as well.
			actionItem := &voter.Actions[index]

			// Update the vault pubkey.
			actionItem.VaultPubKey = vaultPubKey

			// Update the Actions item's MaxGas and GasRate.
			// Note that nothing in this function should require a GasManager BeginBlock.
			gasCoin, err := mgr.GasMgr().GetMaxGas(ctx, actionItem.Chain)
			if err != nil {
				ctx.Logger().Error("fail to get max gas", "chain", actionItem.Chain, "error", err)
				continue
			}
			actionItem.MaxGas = common.Gas{gasCoin}
			actionItem.GasRate = int64(mgr.GasMgr().GetGasRate(ctx, actionItem.Chain).Uint64())

			// UnSafeAddTxOutItem is used to queue the txout item directly, without for instance deducting another fee.
			err = mgr.TxOutStore().UnSafeAddTxOutItem(ctx, mgr, *actionItem, ctx.BlockHeight())
			if err != nil {
				ctx.Logger().Error("fail to add outbound tx", "error", err)
				continue
			}
		}

		// Having requeued all dangling Actions items, set the updated voter.
		mgr.Keeper().SetObservedTxInVoter(ctx, voter)
	}
}

func isActionsItemDangling(voter ObservedTxVoter, i int) bool {
	if i < 0 || i > len(voter.Actions)-1 {
		// No such Actions item exists in the voter.
		return false
	}

	toi := voter.Actions[i]

	// If any OutTxs item matches an Actions item, deem it to be not dangling.
	for _, outboundTx := range voter.OutTxs {
		// The comparison code is based on matchActionItem, as matchActionItem is unimportable.
		// note: Coins.Contains will match amount as well
		matchCoin := outboundTx.Coins.Contains(toi.Coin)
		if !matchCoin && toi.Coin.Asset.Equals(toi.Chain.GetGasAsset()) {
			asset := toi.Chain.GetGasAsset()
			intendToSpend := toi.Coin.Amount.Add(toi.MaxGas.ToCoins().GetCoin(asset).Amount)
			actualSpend := outboundTx.Coins.GetCoin(asset).Amount.Add(outboundTx.Gas.ToCoins().GetCoin(asset).Amount)
			if intendToSpend.Equal(actualSpend) {
				matchCoin = true
			}
		}
		if strings.EqualFold(toi.Memo, outboundTx.Memo) &&
			toi.ToAddress.Equals(outboundTx.ToAddress) &&
			toi.Chain.Equals(outboundTx.Chain) &&
			matchCoin {
			return false
		}
	}
	return true
}

// nolint
type unbondBondProvider struct {
	bondProviderAddress string
	nodeAccountAddress  string
}

func unbondBondProviders(ctx cosmos.Context, mgr *Mgrs, unbondBPAddresses []unbondBondProvider) {
	for _, unbondAddress := range unbondBPAddresses {
		nodeAcc, err := cosmos.AccAddressFromBech32(unbondAddress.nodeAccountAddress)
		if err != nil {
			ctx.Logger().Error("fail to parse address: %s", unbondAddress.nodeAccountAddress, "error", err)
		}

		bps, err := mgr.Keeper().GetBondProviders(ctx, nodeAcc)
		if err != nil {
			ctx.Logger().Error("fail to get bond providers(%s)", nodeAcc)
		}

		bpAcc, err := cosmos.AccAddressFromBech32(unbondAddress.bondProviderAddress)
		if err != nil {
			ctx.Logger().Error("fail to parse address: %s", unbondAddress.bondProviderAddress, "error", err)
		}

		provider := bps.Get(bpAcc)
		providerBond, err := mgr.Keeper().CalcLPLiquidityBond(ctx, common.Address(bpAcc.String()), nodeAcc)
		if err != nil {
			ctx.Logger().Error("fail to get bond provider liquidity: %s", err)
		}
		if !provider.IsEmpty() && providerBond.IsZero() {
			bps.Unbond(bpAcc)
			if ok := bps.Remove(bpAcc); ok {
				if err := mgr.Keeper().SetBondProviders(ctx, bps); err != nil {
					ctx.Logger().Error("fail to save bond providers(%s)", bpAcc, "error", err)
				}
			}
		}

	}
}

type RefundTxCACAO struct {
	sendAddress string
	amount      cosmos.Uint
}

func refundTxsCACAO(ctx cosmos.Context, mgr *Mgrs, refunds []RefundTxCACAO) {
	for _, refund := range refunds {
		if refund.amount.IsZero() {
			continue
		}

		acc, err := cosmos.AccAddressFromBech32(refund.sendAddress)
		if err != nil {
			ctx.Logger().Error("fail to parse address: %s", refund.sendAddress, "error", err)
			continue
		}

		if err := mgr.Keeper().SendFromModuleToAccount(ctx, ReserveName, acc, common.NewCoins(common.NewCoin(common.BaseNative, refund.amount))); err != nil {
			ctx.Logger().Error("fail to send provider reward: %s", refund.sendAddress, "error", err)
		}
	}
}

type LiquidityProvidersSlash struct {
	Asset             common.Asset
	BondAddressString string
	LPAddressString   string
	LPUnits           cosmos.Uint
}

type ReserveSlash struct {
	Asset common.Asset
	Units cosmos.Uint
}

func refundLPSlashes(ctx cosmos.Context, mgr *Mgrs, lpSlashes []LiquidityProvidersSlash, reserveAddressString string) error {
	var reserveSlash []ReserveSlash
	for _, lpSlash := range lpSlashes {
		bondAddress, err := cosmos.AccAddressFromBech32(lpSlash.BondAddressString)
		if err != nil {
			ctx.Logger().Error("failed to get address", "error", err)
			return err
		}

		lpAddress, err := common.NewAddress(lpSlash.LPAddressString, GetCurrentVersion())
		if err != nil {
			ctx.Logger().Error("failed to get address", "error", err)
			return err
		}

		lp, err := mgr.Keeper().GetLiquidityProvider(ctx, lpSlash.Asset, lpAddress)
		if err != nil {
			ctx.Logger().Error("failed to get liquidity provider", "error", err)
			return err
		}

		// Move units and bonded nodes back to LP
		lp.Units = lpSlash.LPUnits
		lp.BondedNodes = []types.LPBondedNode{
			{
				NodeAddress: bondAddress,
				Units:       lpSlash.LPUnits,
			},
		}

		mgr.Keeper().SetLiquidityProvider(ctx, lp)
		hasAsset := false
		for i, reserve := range reserveSlash {
			if reserve.Asset == lpSlash.Asset {
				reserveSlash[i].Units = reserveSlash[i].Units.Add(lpSlash.LPUnits)
				hasAsset = true
				break
			}
		}

		if !hasAsset {
			reserveSlash = append(reserveSlash, ReserveSlash{
				Asset: lpSlash.Asset,
				Units: lpSlash.LPUnits,
			})
		}
	}

	// LP units went to Reserve, after moving units back, remove from there
	for _, lpReserve := range reserveSlash {
		reserveAddress, err := common.NewAddress(reserveAddressString, GetCurrentVersion())
		if err != nil {
			ctx.Logger().Error("failed to get address", "error", err)
			return err
		}
		reserveLP, err := mgr.Keeper().GetLiquidityProvider(ctx, lpReserve.Asset, reserveAddress)
		if err != nil {
			ctx.Logger().Error("failed to get liquidity provider", "error", err)
			return err
		}

		reserveLP.Units = reserveLP.Units.Sub(lpReserve.Units)
		mgr.Keeper().SetLiquidityProvider(ctx, reserveLP)
	}

	return nil
}

// makeFakeTxInObservation - accepts an array of unobserved inbounds, queries for active node accounts, and makes
// a fake observation for each validator and unobserved TxIn. Once enough nodes have "observed" each inbound the tx will be
// processed as normal.
func makeFakeTxInObservation(ctx cosmos.Context, mgr *Mgrs, txs ObservedTxs) error {
	activeNodes, err := mgr.Keeper().ListActiveValidators(ctx)
	if err != nil {
		ctx.Logger().Error("Failed to get active nodes", "err", err)
		return err
	}

	handler := NewObservedTxInHandler(mgr)

	for _, na := range activeNodes {
		txInMsg := NewMsgObservedTxIn(txs, na.NodeAddress)
		_, err := handler.handle(ctx, *txInMsg)
		if err != nil {
			ctx.Logger().Error("failed ObservedTxIn handler", "error", err)
			continue
		}
	}

	return nil
}

type DroppedSwapOutTx struct {
	inboundHash string
	gasAsset    common.Asset
}

// refundDroppedSwapOutFromCACAO refunds a dropped swap out TX that originated from $CACAO

// These txs completed the swap to the EVM gas asset, but bifrost dropped the final swap out outbound
// To refund:
// 1. Credit the gas asset pool the amount of gas asset that never left
// 2. Deduct the corresponding amount of CACAO from the pool, as that will be refunded
// 3. Send the user their CACAO back
//
//lint:ignore ST1005 We intentionally capitalize this error message
func refundDroppedSwapOutFromCACAO(ctx cosmos.Context, mgr *Mgrs, droppedTx DroppedSwapOutTx) error {
	txId, err := common.NewTxID(droppedTx.inboundHash)
	if err != nil {
		return err
	}

	txVoter, err := mgr.Keeper().GetObservedTxInVoter(ctx, txId)
	if err != nil {
		return err
	}

	if txVoter.OutTxs != nil {
		return fmt.Errorf("For a dropped swap out there should be no out_txs")
	}

	// Get the original inbound, if it's not for CACAO, skip
	inboundTx := txVoter.Tx.Tx
	if !inboundTx.Chain.IsBASEChain() {
		return fmt.Errorf("Inbound tx isn't from mayachain")
	}

	inboundCoins := inboundTx.Coins
	if len(inboundCoins) != 1 || !inboundCoins[0].Asset.IsNativeBase() {
		return fmt.Errorf("Inbound coin is not native CACAO")
	}

	inboundCACAO := inboundCoins[0]
	swapperCACAOAddr := inboundTx.FromAddress

	if len(txVoter.Actions) == 0 {
		return fmt.Errorf("Tx Voter has empty Actions")
	}

	// gasAssetCoin is the gas asset that was swapped to for the swap out
	// Since the swap out was dropped, this amount of the gas asset never left the pool.
	// This amount should be credited back to the pool since it was originally deducted when mayanode sent the swap out
	gasAssetCoin := txVoter.Actions[0].Coin
	if !gasAssetCoin.Asset.Equals(droppedTx.gasAsset) {
		return fmt.Errorf("Tx Voter action coin isn't swap out gas asset")
	}

	gasPool, err := mgr.Keeper().GetPool(ctx, droppedTx.gasAsset)
	if err != nil {
		return err
	}

	totalGasAssetAmt := cosmos.NewUint(0)

	// If the outbound was split between multiple Asgards, add up the full amount here
	for _, action := range txVoter.Actions {
		totalGasAssetAmt = totalGasAssetAmt.Add(action.Coin.Amount)
	}

	// Credit Gas Pool the Gas Asset balance, deduct the CACAO balance
	gasPool.BalanceAsset = gasPool.BalanceAsset.Add(totalGasAssetAmt)
	gasPool.BalanceCacao = gasPool.BalanceCacao.Sub(inboundCACAO.Amount)

	// Update the pool
	if err = mgr.Keeper().SetPool(ctx, gasPool); err != nil {
		return err
	}

	addrAcct, err := swapperCACAOAddr.AccAddress()
	if err != nil {
		ctx.Logger().Error("fail to create acct in migrate store to v98", "error", err)
	}

	cacaoCoins := common.NewCoins(inboundCACAO)

	// Send user their funds
	err = mgr.Keeper().SendFromModuleToAccount(ctx, AsgardName, addrAcct, cacaoCoins)
	if err != nil {
		return err
	}

	memo := fmt.Sprintf("REFUND:%s", inboundTx.ID)

	// Generate a fake TxID from the refund memo for Midgard to record.
	// Since the inbound hash is expected to be unique, the sha256 hash is expected to be unique.
	hash := fmt.Sprintf("%X", sha256.Sum256([]byte(memo)))
	fakeTxID, err := common.NewTxID(hash)
	if err != nil {
		return err
	}

	// create and emit a fake tx and swap event to keep pools balanced in Midgard
	fakeSwapTx := common.Tx{
		ID:          fakeTxID,
		Chain:       common.ETHChain,
		FromAddress: txVoter.Actions[0].ToAddress,
		ToAddress:   common.Address(txVoter.Actions[0].Aggregator),
		Coins:       common.NewCoins(gasAssetCoin),
		Memo:        memo,
	}

	swapEvt := NewEventSwap(
		droppedTx.gasAsset,
		cosmos.ZeroUint(),
		cosmos.ZeroUint(),
		cosmos.ZeroUint(),
		cosmos.ZeroUint(),
		fakeSwapTx,
		inboundCACAO,
		cosmos.ZeroUint(),
	)

	if err := mgr.EventMgr().EmitEvent(ctx, swapEvt); err != nil {
		ctx.Logger().Error("fail to emit fake swap event", "error", err)
	}

	return nil
}

func deductFromAsgardModule(ctx cosmos.Context, mgr *Mgrs, sAsset common.Asset) error {
	asgardModuleBalance := mgr.Keeper().GetBalanceOfModule(ctx, AsgardName, sAsset.Native())
	if asgardModuleBalance.IsZero() {
		ctx.Logger().Info("no asgard module balance for asset", "asset", sAsset.String())
		return nil
	}

	err := mgr.Keeper().SendFromModuleToModule(ctx, AsgardName, ModuleName, common.NewCoins(common.NewCoin(sAsset, asgardModuleBalance)))
	if err != nil {
		ctx.Logger().Error("fail to send from module to asgard", "error", err)
		return err
	}

	if err := mgr.Keeper().BurnFromModule(ctx, ModuleName, common.NewCoin(sAsset, asgardModuleBalance)); err != nil {
		ctx.Logger().Error("fail to burn synth asset", "error", err)
		return err
	}

	return nil
}

type BondedNodeRemovalParams struct {
	LPAddress         common.Address
	BondedNodeAddress common.Address
	Asset             common.Asset
}

func removeBondedNodeFromLP(ctx cosmos.Context, mgr *Mgrs, params BondedNodeRemovalParams) (bool, error) {
	removed := false
	bondedNodeToRemove, err := params.BondedNodeAddress.AccAddress()
	if err != nil {
		return removed, err
	}

	lp, err := mgr.K.GetLiquidityProvider(ctx, params.Asset, params.LPAddress)
	if err != nil {
		return removed, err
	}

	if len(lp.BondedNodes) == 0 {
		ctx.Logger().Error("failed to remove bonded node", "bonded_node", params.BondedNodeAddress.String(), "liquidity_provider", params.LPAddress.String())
		return removed, nil
	}

	var filteredBondedNodes []types.LPBondedNode
	for _, bondedNode := range lp.BondedNodes {
		if bondedNode.NodeAddress.Equals(bondedNodeToRemove) {
			ctx.Logger().Info("removing bonded node from LP", "bonded_node", bondedNode.NodeAddress.String(), "liquidity_provider", lp.CacaoAddress.String())
			removed = true
			continue
		}
		filteredBondedNodes = append(filteredBondedNodes, bondedNode)
	}

	if removed {
		lp.BondedNodes = filteredBondedNodes
		mgr.K.SetLiquidityProvider(ctx, lp)
	}

	return removed, nil
}

func makeTxID(fromAddress common.Address, toAddress common.Address, coins common.Coins, memo string) string {
	str := fmt.Sprintf("%s|%s|%s%s", fromAddress, toAddress, coins, memo)
	return fmt.Sprintf("%X", sha256.Sum256([]byte(str)))
}

// resetObservationHeights will force reset the last chain and last observed heights for
// all active nodes.
func resetObservationHeights(ctx cosmos.Context, mgr *Mgrs, version int, chain common.Chain, height int64) {
	defer func() {
		if err := recover(); err != nil {
			ctx.Logger().Error(fmt.Sprintf("fail to migrate store to v%d", version), "error", err)
		}
	}()

	// get active nodes
	activeNodes, err := mgr.Keeper().ListActiveValidators(ctx)
	if err != nil {
		ctx.Logger().Error("failed to get active nodes", "err", err)
		return
	}

	// force set last observed height on all nodes
	for _, node := range activeNodes {
		if err := mgr.Keeper().ForceSetLastObserveHeight(ctx, chain, node.NodeAddress, height); err != nil {
			ctx.Logger().Error("failed to force set last observe height", "err", err, "node", node.NodeAddress, "chain", chain, "height", height)
		}
	}

	// force set chain height
	if err := mgr.Keeper().ForceSetLastChainHeight(ctx, chain, height); err != nil {
		ctx.Logger().Error("failed to force set last chain height", "err", err, "chain", chain, "height", height)
	}
}

// Fixes insolvency for a given asset and amount by subtracting funds from the vault.
func fixInsolvency(ctx cosmos.Context, mgr *Mgrs, vault *Vault, asset common.Asset, amount cosmos.Uint) {
	coin := common.NewCoin(asset, amount)
	ctx.Logger().Info("Fixing insolvency",
		"vault_pubkey", vault.PubKey.String(),
		"amount", amount.String(),
		"asset", asset.String())
	vault.SubFunds(common.NewCoins(coin))

	if err := mgr.Keeper().SetVault(ctx, *vault); err != nil {
		ctx.Logger().Error("fail to save vault after insolvency fix", "error", err)
		return
	}
}

func populateCoinDecimals(ctx cosmos.Context, mgr *Mgrs, coins common.Coins) {
	for i := range coins {
		if coins[i].Decimals != 0 {
			continue
		}

		// Try to get decimals from pool
		pool, err := mgr.Keeper().GetPool(ctx, coins[i].Asset.GetLayer1Asset())
		if err != nil {
			// Pool doesn't exist, use chain's gas asset decimal as default
			coins[i].Decimals = coins[i].Asset.GetChain().GetGasAssetDecimal()
		} else {
			coins[i].Decimals = pool.Decimals
		}
	}
}

func updateVoterDecimals(ctx cosmos.Context, mgr *Mgrs, voter *ObservedTxVoter) {
	// Update main consensus tx
	if len(voter.Tx.Tx.Coins) > 0 {
		populateCoinDecimals(ctx, mgr, voter.Tx.Tx.Coins)
	}
	if len(voter.Tx.Tx.Gas) > 0 {
		populateCoinDecimals(ctx, mgr, common.Coins(voter.Tx.Tx.Gas))
	}

	// Update all observed txs
	for j := range voter.Txs {
		if len(voter.Txs[j].Tx.Coins) > 0 {
			populateCoinDecimals(ctx, mgr, voter.Txs[j].Tx.Coins)
		}
		if len(voter.Txs[j].Tx.Gas) > 0 {
			populateCoinDecimals(ctx, mgr, common.Coins(voter.Txs[j].Tx.Gas))
		}
	}
}

type failedOutbound struct {
	txID      common.TxID
	chain     common.Chain
	toAddress common.Address
	asset     common.Asset
	amount    cosmos.Uint
	memo      string
}

func makeFailedOutbound(txID common.TxID, chain common.Chain, toAddress common.Address, asset common.Asset, amount cosmos.Uint) failedOutbound {
	return failedOutbound{
		txID:      txID,
		chain:     chain,
		toAddress: toAddress,
		asset:     asset,
		amount:    amount,
		memo:      NewOutboundMemo(txID).String(),
	}
}

func retryFailedOutbounds(ctx cosmos.Context, mgr *Mgrs, failedOutbounds []failedOutbound) {
	activeAsgards, err := mgr.Keeper().GetAsgardVaultsByStatus(ctx, ActiveVault)
	if err != nil || len(activeAsgards) == 0 {
		ctx.Logger().Error("fail to get active asgard vaults", "error", err)
		return
	}
	if len(activeAsgards) > 1 {
		signingTransactionPeriod := mgr.GetConstants().GetInt64Value(constants.SigningTransactionPeriod)
		activeAsgards = mgr.Keeper().SortBySecurity(ctx, activeAsgards, signingTransactionPeriod)
	}
	vaultPubKey := activeAsgards[0].PubKey

	for _, outbound := range failedOutbounds {
		maxGas, err := mgr.GasMgr().GetMaxGas(ctx, outbound.chain)
		if err != nil {
			ctx.Logger().Error("fail to get max gas", "chain", outbound.chain, "error", err)
			continue
		}

		toi := TxOutItem{
			Chain:       outbound.chain,
			InHash:      outbound.txID,
			ToAddress:   outbound.toAddress,
			Coin:        common.NewCoin(outbound.asset, outbound.amount),
			MaxGas:      common.Gas{maxGas},
			GasRate:     int64(mgr.GasMgr().GetGasRate(ctx, outbound.chain).Uint64()),
			VaultPubKey: vaultPubKey,
			Memo:        outbound.memo,
		}

		if err := mgr.TxOutStore().UnSafeAddTxOutItem(ctx, mgr, toi, ctx.BlockHeight()); err != nil {
			ctx.Logger().Error("fail to retry failed outbound", "txID", outbound.txID, "error", err)
			continue
		}

		ctx.Logger().Info("Successfully retried failed outbound", "txID", outbound.txID, "chain", outbound.chain, "amount", outbound.amount)
	}
}

// migrateLegacy1e8TransactionFeeRate updates all KVStore network fees from legacy 1e8 TransactionFeeRate
// to gas rate units TransactionFeeRate.
func migrateLegacy1e8TransactionFeeRate(ctx cosmos.Context, mgr *Mgrs) error {
	for _, chain := range common.AllChains {
		_, gasRateUnitsPerOne := chain.GetGasUnits()

		if gasRateUnitsPerOne.Equal(cosmos.NewUint(common.One)) {
			// This is already in the right units.
			continue
		}

		if chain.IsBASEChain() {
			// GetGasUnits doesn't have a MAYAChain entry, skip this.
			continue
		}

		networkFee, err := mgr.Keeper().GetNetworkFee(ctx, chain)
		if networkFee.TransactionFeeRate == 0 || gasRateUnitsPerOne.IsZero() {
			ctx.Logger().Error("invalid legacy network fee", "chain", chain, "TransactionFeeRate", networkFee.TransactionFeeRate, "gasRateUnitsPerOne", gasRateUnitsPerOne)
			continue
		}
		if err != nil {
			ctx.Logger().Error("fail to get network fee", "error", err, "chain")
			continue
		}
		networkFee.TransactionFeeRate = cosmos.NewUint(networkFee.TransactionFeeRate).Mul(gasRateUnitsPerOne).QuoUint64(common.One).Uint64()
		if err := mgr.Keeper().SaveNetworkFee(ctx, chain, networkFee); err != nil {
			ctx.Logger().Error("fail to save network fee", "error", err, "chain", chain, "TransactionFeeRate", networkFee.TransactionFeeRate, "gasRateUnitsPerOne", gasRateUnitsPerOne)
			continue
		}
	}

	return nil
}

func adjustAssetFeeMultipliers(ctx sdk.Context, mgr *Mgrs) error {
	// ------------------------------ Asset Gas Multiplier Adjustments ------------------------------
	//
	// We are going to adjust the target surplus and multipliers for all assets. The steps are:
	// 1. Adjust the target surplus to 10k CACAO
	// 2. Compute the new multiplier for each asset
	// 3. If the multiplier is less than or equal to 100%, do nothing
	// 4. If the multiplier is greater than 100%, increase the withheld amount so that the multiplier is equal to 100%

	// Adjust the target surplus to 10k CACAO
	mgr.Keeper().SetMimir(ctx, constants.TargetOutboundFeeSurplusRune.String(), 10000_0000000000) // 10k x 10^10

	// Adjust minimum DOFM multiplier to 1%
	// https://gitlab.com/thorchain/thornode/-/issues/2239#note_2690577110
	mgr.Keeper().SetMimir(ctx, constants.MinOutboundFeeMultiplierBasisPoints.String(), 100)

	// Gather all the parameters for the multiplier calculation
	targetSurplus := cosmos.NewUint(uint64(mgr.Keeper().GetConfigInt64(ctx, constants.TargetOutboundFeeSurplusRune)))
	maxMultiplier := cosmos.NewUint(uint64(mgr.Keeper().GetConfigInt64(ctx, constants.MaxOutboundFeeMultiplierBasisPoints)))
	minMultiplier := cosmos.NewUint(uint64(mgr.Keeper().GetConfigInt64(ctx, constants.MinOutboundFeeMultiplierBasisPoints)))

	// Collect all the assets via pool iterator (copied from querier.go outbound fees endpoint)
	var assets []common.Asset
	iterator := mgr.Keeper().GetPoolIterator(ctx)
	defer iterator.Close()
	for ; iterator.Valid(); iterator.Next() {
		var pool Pool
		if err := mgr.Keeper().Cdc().Unmarshal(iterator.Value(), &pool); err != nil {
			return fmt.Errorf("fail to unmarshal pool: %w", err)
		}

		if pool.Asset.IsNative() {
			// To avoid clutter do not by default display the outbound fees
			// of MAYAChain Assets other than CACAO.
			continue
		}
		if pool.BalanceAsset.IsZero() || pool.BalanceCacao.IsZero() {
			// A Layer 1 Asset's pool must have both depths be non-zero
			// for any outbound fee withholding or gas reimbursement to take place.
			// (This can take place even if the PoolUnits are zero and all liquidity is synths.)
			continue
		}
		if pool.Status != types.PoolStatus_Available {
			// A Layer 1 Asset's pool must be available
			// for any outbound fee withholding or gas reimbursement to take place.
			continue
		}

		assets = append(assets, pool.Asset)
	}

	type feesAndMultiplier struct {
		withheld   cosmos.Uint
		spent      cosmos.Uint
		surplus    cosmos.Uint
		multiplier cosmos.Uint
	}

	getFeesAndMultiplier := func(ctx cosmos.Context, asset common.Asset) (feesAndMultiplier, error) {
		var err error
		var fem feesAndMultiplier
		fem.withheld, err = mgr.Keeper().GetOutboundFeeWithheldCacao(ctx, asset)
		if err != nil {
			return fem, err
		}
		fem.spent, err = mgr.Keeper().GetOutboundFeeSpentCacao(ctx, asset)
		if err != nil {
			return fem, err
		}
		// Spent can exceed withheld (e.g. historical accounting); Sub would panic.
		fem.surplus = common.SafeSub(fem.withheld, fem.spent)
		fem.multiplier = mgr.GasMgr().CalcOutboundFeeMultiplier(ctx, targetSurplus,
			fem.spent, fem.withheld, maxMultiplier, minMultiplier)
		return fem, nil
	}

	processAsset := func(asset common.Asset, targetMultiplier cosmos.Uint) error {
		before, err := getFeesAndMultiplier(ctx, asset)
		if err != nil {
			ctx.Logger().Error("failed to get fees and multiplier before adjustment", "asset", asset, "error", err)
			return err
		}

		equilibriumSurplus := mgr.Keeper().GetSurplusForTargetMultiplier(ctx, targetMultiplier)
		if before.multiplier.LTE(targetMultiplier) {
			ctx.Logger().Info("multiplier is less than 100%; no adjustment needed",
				"asset", asset,
				"multiplier", before.multiplier,
				"surplus", before.surplus,
				"target_multiplier", targetMultiplier,
				"equilibrium_surplus", equilibriumSurplus,
				"withheld_adjustment", "none",
			)
			return nil
		}

		// Increase withheld so that the multiplier is equal to 100%.
		// Surplus used by the multiplier is SafeSub(withheld, spent). Target surplus at 100% is
		// equilibriumSurplus, so we want withheld_after = spent + equilibriumSurplus.
		// That covers both normal surplus (withheld > spent) and spent > withheld: the latter
		// needs an extra (spent - withheld) on top of equilibriumSurplus − SafeSub(withheld, spent).
		targetWithheld := before.spent.Add(equilibriumSurplus)
		// targetWithheld is always > before.withheld here because multiplier > targetMultiplier
		// implies surplus < equilibriumSurplus, so withheld < spent + equilibriumSurplus.
		// SafeSub is used defensively to avoid any panic on unexpected state.
		withheldAdjustment := common.SafeSub(targetWithheld, before.withheld)
		err = mgr.Keeper().AddToOutboundFeeWithheldCacao(ctx, asset, withheldAdjustment)
		if err != nil {
			ctx.Logger().Error("failed to adjust withheld amount", "asset", asset, "adjustment", withheldAdjustment, "error", err)
			return err
		}

		after, err := getFeesAndMultiplier(ctx, asset)
		if err != nil {
			ctx.Logger().Error("failed to get fees and multiplier after adjustment", "asset", asset, "error", err)
			return err
		}

		ctx.Logger().Info("multiplier was greater than target; adjusted",
			"asset", asset,
			"before_withheld", before.withheld,
			"before_surplus", before.surplus,
			"before_multiplier", before.multiplier,
			"target_multiplier", targetMultiplier,
			"equilibrium_surplus", equilibriumSurplus,
			"adjustment", withheldAdjustment,
			"after_withheld", after.withheld,
			"after_surplus", after.surplus,
			"after_multiplier", after.multiplier,
		)

		return nil
	}

	for _, asset := range assets {
		err := processAsset(asset, cosmos.NewUint(10_000)) // target 100% multiplier
		if err != nil {
			return err
		}
	}

	return nil
}

// removeKujiXrdDecommissionedState clears MAYA's residual state for the KUJI
// and XRD chains whose bifrost daemons have been decommissioned. Used by the
// per-build scheduled-migration `processMigration` bodies so the chain/asset
// list is defined once.
//
// State touched:
//
//   - KUJI.KUJI, KUJI.USK, XRD.XRD, XRD.XUSDC-RESOURCE_RDX1T4UPR78GUUAPV5EPT7D7PTEKK9MQHY605ZGMS33MCSZEN8L9FAC8VF
//     balances on every Active and Retiring asgard are zeroed.
//   - Every pending TxOut entry whose Chain is KUJI or XRD is dropped from the
//     TxOut store; blocks that drain to empty are removed entirely.
func removeKujiXrdDecommissionedState(ctx cosmos.Context, mgr *Mgrs) {
	uskAsset, err := common.NewAsset("KUJI.USK")
	if err != nil {
		ctx.Logger().Error("scheduled migration kuji/xrd: fail to parse KUJI.USK asset", "error", err)
		return
	}
	xusdcAsset, err := common.NewAsset("XRD.XUSDC-RESOURCE_RDX1T4UPR78GUUAPV5EPT7D7PTEKK9MQHY605ZGMS33MCSZEN8L9FAC8VF")
	if err != nil {
		ctx.Logger().Error("scheduled migration kuji/xrd: fail to parse XRD.XUSDC asset", "error", err)
		return
	}
	chains := []common.Chain{common.KUJIChain, common.XRDChain}
	assets := []common.Asset{common.KUJIAsset, uskAsset, common.XRDAsset, xusdcAsset}
	removeDecommissionedChainState(ctx, mgr, chains, assets, "scheduled migration kuji/xrd")
}

// removeDecommissionedChainState writes off residual asset balances and prunes
// any pending TxOut items for chains whose bifrost daemons have been
// decommissioned. Used by scheduled / store migrations.
//
//   - Iterates Active and Retiring asgards; for each vault that still records
//     a non-zero balance for any asset in `assets`, subtracts the full balance
//     so vault.Coins matches reality (i.e. zero, since the chain can no longer
//     be observed or signed).
//   - Iterates the TxOut store; for each scheduled outbound whose chain matches
//     any chain in `chains`, drops the entry. Blocks that become empty after
//     filtering are cleared from the store entirely.
//
// The `label` argument is prefixed onto every log line so the caller's
// migration identifier (e.g. "scheduled migration: kuji/xrd") is identifiable
// in the journal.
func removeDecommissionedChainState(
	ctx cosmos.Context,
	mgr *Mgrs,
	chains []common.Chain,
	assets []common.Asset,
	label string,
) {
	// Per-entry success log lines are intentionally omitted: a chaosnet run can
	// touch thousands of TxOut entries, and the exact mutations are
	// deterministically recoverable from a state diff between the firing block
	// and the previous block. We keep ERROR lines (which carry information not
	// otherwise reachable through state) and emit a single INFO summary at the
	// end so an on-call operator can confirm what the helper did at a glance.
	var (
		vaultsTouched      int
		assetsZeroed       int
		poolsRemoved       int
		outboundsDropped   int
		txOutBlocksRewrite int
		txOutBlocksCleared int
	)

	// --- Vaults: zero residual balances for the targeted assets --------------
	statuses := []VaultStatus{ActiveVault, RetiringVault}
	for _, status := range statuses {
		vaults, err := mgr.Keeper().GetAsgardVaultsByStatus(ctx, status)
		if err != nil {
			ctx.Logger().Error(label+": fail to get asgard vaults",
				"status", status.String(), "error", err)
			continue
		}
		for i := range vaults {
			v := vaults[i]
			changed := false
			for _, asset := range assets {
				coin := v.GetCoin(asset)
				if coin.Amount.IsZero() {
					continue
				}
				v.SubFunds(common.NewCoins(common.NewCoin(asset, coin.Amount)))
				changed = true
				assetsZeroed++
			}
			if !changed {
				continue
			}
			vaultsTouched++
			if err := mgr.Keeper().SetVault(ctx, v); err != nil {
				ctx.Logger().Error(label+": fail to save vault",
					"vault", v.PubKey.String(), "error", err)
			}
		}
	}

	// --- Pools: suspend, zero, and remove for the targeted assets ----------
	//
	// The chain is decommissioned, the pool can no longer be swapped against
	// (LP units are 0 by the time we get here — ragnarok has long since drained
	// them), and the residual balance_asset field would otherwise break the
	// PoolsInvariant once vault.Coins has been zeroed above. Suspend first so
	// any consumer reading state mid-block observes a defined status, persist
	// the zeroed state for off-chain auditability, then remove the record.
	for _, asset := range assets {
		if !mgr.Keeper().PoolExist(ctx, asset) {
			continue
		}
		pool, err := mgr.Keeper().GetPool(ctx, asset)
		if err != nil {
			ctx.Logger().Error(label+": fail to get pool",
				"asset", asset.String(), "error", err)
			continue
		}
		pool.Status = PoolSuspended
		pool.LPUnits = cosmos.ZeroUint()
		pool.SynthUnits = cosmos.ZeroUint()
		pool.BalanceCacao = cosmos.ZeroUint()
		pool.BalanceAsset = cosmos.ZeroUint()
		pool.PendingInboundCacao = cosmos.ZeroUint()
		pool.PendingInboundAsset = cosmos.ZeroUint()
		if err := mgr.Keeper().SetPool(ctx, pool); err != nil {
			ctx.Logger().Error(label+": fail to save zeroed pool before removal",
				"asset", asset.String(), "error", err)
			continue
		}
		mgr.Keeper().RemovePool(ctx, asset)
		poolsRemoved++
	}

	// --- TxOut store: drop pending outbounds for the targeted chains --------
	type txOutPatch struct {
		height   int64
		filtered []TxOutItem
	}
	var patches []txOutPatch

	iter := mgr.Keeper().GetTxOutIterator(ctx)
	for ; iter.Valid(); iter.Next() {
		var txOut TxOut
		if err := mgr.Keeper().Cdc().Unmarshal(iter.Value(), &txOut); err != nil {
			ctx.Logger().Error(label+": fail to unmarshal txout", "error", err)
			continue
		}
		filtered := make([]TxOutItem, 0, len(txOut.TxArray))
		dropped := 0
		for _, item := range txOut.TxArray {
			drop := false
			for _, c := range chains {
				if item.Chain.Equals(c) {
					drop = true
					break
				}
			}
			if drop {
				dropped++
				continue
			}
			filtered = append(filtered, item)
		}
		if dropped > 0 {
			outboundsDropped += dropped
			patches = append(patches, txOutPatch{height: txOut.Height, filtered: filtered})
		}
	}
	iter.Close()

	for _, p := range patches {
		if len(p.filtered) == 0 {
			if err := mgr.Keeper().ClearTxOut(ctx, p.height); err != nil {
				ctx.Logger().Error(label+": fail to clear empty txout",
					"height", p.height, "error", err)
				continue
			}
			txOutBlocksCleared++
			continue
		}
		txOut := &TxOut{Height: p.height, TxArray: p.filtered}
		if err := mgr.Keeper().SetTxOut(ctx, txOut); err != nil {
			ctx.Logger().Error(label+": fail to save filtered txout",
				"height", p.height, "error", err)
			continue
		}
		txOutBlocksRewrite++
	}

	ctx.Logger().Info(label+": complete",
		"vaults_touched", vaultsTouched,
		"assets_zeroed", assetsZeroed,
		"pools_removed", poolsRemoved,
		"outbounds_dropped", outboundsDropped,
		"txout_blocks_rewritten", txOutBlocksRewrite,
		"txout_blocks_cleared", txOutBlocksCleared)
}
