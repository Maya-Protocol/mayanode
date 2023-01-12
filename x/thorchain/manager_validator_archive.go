package thorchain

import (
	"errors"
	"fmt"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
)

func (vm *validatorMgrV87) ragnarokBondV89(ctx cosmos.Context, nth int64, mgr Manager) error {
	// bond should be returned on the back 10, not the first 10
	nth -= 10
	if nth < 1 {
		return nil
	}

	nas, err := vm.k.ListValidatorsWithBond(ctx)
	if err != nil {
		ctx.Logger().Error("can't get nodes", "error", err)
		return err
	}
	// nth * 10 == the amount of the bond we want to send
	for _, na := range nas {
		naBond, err := mgr.Keeper().CalcNodeLiquidityBond(ctx, na)
		if err != nil {
			return err
		}
		if naBond.IsZero() {
			continue
		}
		if vm.k.VaultExists(ctx, na.PubKeySet.Secp256k1) {
			ygg, err := vm.k.GetVault(ctx, na.PubKeySet.Secp256k1)
			if err != nil {
				return err
			}
			if ygg.HasFunds() {
				ctx.Logger().Info("skip bond refund due to remaining funds", "node address", na.NodeAddress)
				continue
			}
		}

		if nth >= 9 { // cap at 10
			nth = 10
		}
		amt := naBond.MulUint64(uint64(nth)).QuoUint64(10)

		// refund bond
		txOutItem := TxOutItem{
			Chain:      common.BaseAsset().Chain,
			ToAddress:  na.BondAddress,
			InHash:     common.BlankTxID,
			Coin:       common.NewCoin(common.BaseAsset(), amt),
			Memo:       NewRagnarokMemo(common.BlockHeight(ctx)).String(),
			ModuleName: BondName,
		}
		ok, err := vm.txOutStore.TryAddTxOutItem(ctx, mgr, txOutItem)
		if err != nil {
			if !errors.Is(err, ErrNotEnoughToPayFee) {
				return err
			}
			ok = true
		}
		if !ok {
			continue
		}

		// add a pending rangarok transaction
		pending, err := vm.k.GetRagnarokPending(ctx)
		if err != nil {
			return fmt.Errorf("fail to get ragnarok pending: %w", err)
		}
		vm.k.SetRagnarokPending(ctx, pending+1)

		if err := mgr.Slasher().SlashNodeAccountLP(ctx, na, amt); err != nil {
			return ErrInternal(err, "fail to slash node account")
		}

		tx := common.Tx{}
		tx.ID = common.BlankTxID
		tx.FromAddress = na.BondAddress
		bondEvent := NewEventBond(amt, BondCost, tx)
		if err := mgr.EventMgr().EmitEvent(ctx, bondEvent); err != nil {
			return fmt.Errorf("fail to emit bond event: %w", err)
		}
	}

	return nil
}
