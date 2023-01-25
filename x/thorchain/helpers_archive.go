package thorchain

import (
	"errors"
	"fmt"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
)

func refundBondV88(ctx cosmos.Context, tx common.Tx, acc cosmos.AccAddress, nodeAcc *NodeAccount, mgr Manager) error {
	if nodeAcc.Status == NodeActive {
		ctx.Logger().Info("node still active, cannot refund bond", "node address", nodeAcc.NodeAddress, "node pub key", nodeAcc.PubKeySet.Secp256k1)
		return nil
	}

	// ensures nodes don't return bond while being churned into the network
	// (removing their bond last second)
	if nodeAcc.Status == NodeReady {
		ctx.Logger().Info("node ready, cannot refund bond", "node address", nodeAcc.NodeAddress, "node pub key", nodeAcc.PubKeySet.Secp256k1)
		return nil
	}

	ygg := Vault{}
	if mgr.Keeper().VaultExists(ctx, nodeAcc.PubKeySet.Secp256k1) {
		var err error
		ygg, err = mgr.Keeper().GetVault(ctx, nodeAcc.PubKeySet.Secp256k1)
		if err != nil {
			return err
		}
		if !ygg.IsYggdrasil() {
			return errors.New("this is not a Yggdrasil vault")
		}
	}

	bp, err := mgr.Keeper().GetBondProviders(ctx, nodeAcc.NodeAddress)
	if err != nil {
		return ErrInternal(err, fmt.Sprintf("fail to get bond providers(%s)", nodeAcc.NodeAddress))
	}

	// Calculate total value (in rune) the Yggdrasil pool has
	yggRune, err := getTotalYggValueInRune(ctx, mgr.Keeper(), ygg)
	if err != nil {
		return fmt.Errorf("fail to get total ygg value in RUNE: %w", err)
	}

	nodeBond, err := mgr.Keeper().CalcNodeLiquidityBond(ctx, *nodeAcc)
	if err != nil {
		return ErrInternal(err, fmt.Sprintf("fail to get node liquidity bond (%s)", nodeAcc.NodeAddress))
	}

	if nodeBond.LT(yggRune) {
		ctx.Logger().Error("Node Account left with more funds in their Yggdrasil vault than their bond's value", "address", nodeAcc.NodeAddress, "ygg-value", yggRune, "bond", nodeBond)
	}
	// slashing 1.5 * yggdrasil remains
	slashRune := yggRune.MulUint64(3).QuoUint64(2)
	if slashRune.GT(nodeBond) {
		slashRune = nodeBond
	}

	if err := mgr.Slasher().SlashNodeAccountLP(ctx, *nodeAcc, slashRune); err != nil {
		return ErrInternal(err, "fail to slash node account")
	}

	provider := bp.Get(acc)

	providerBond, err := mgr.Keeper().CalcLPLiquidityBond(ctx, common.Address(provider.BondAddress.String()))
	if err != nil {
		return ErrInternal(err, "fail to get bond provider liquidity")
	}

	if !provider.IsEmpty() && !nodeBond.IsZero() && !providerBond.IsZero() {

		bp.Unbond(provider.BondAddress)

		toAddress, err := common.NewAddress(provider.BondAddress.String())
		if err != nil {
			return fmt.Errorf("fail to parse bond address: %w", err)
		}

		// calculate rewards for bond provider
		//  Rewards * (ProviderBond / NodeBond)
		if !nodeAcc.Reward.IsZero() {
			bondRewards := common.GetSafeShare(providerBond, nodeBond, nodeAcc.Reward)
			nodeAcc.Reward = common.SafeSub(nodeAcc.Reward, bondRewards)

			// refund bond
			txOutItem := TxOutItem{
				Chain:      common.BaseAsset().Chain,
				ToAddress:  toAddress,
				InHash:     tx.ID,
				Coin:       common.NewCoin(common.BaseAsset(), bondRewards),
				ModuleName: BondName,
			}
			_, err = mgr.TxOutStore().TryAddTxOutItem(ctx, mgr, txOutItem)
			if err != nil {
				return fmt.Errorf("fail to add outbound tx: %w", err)
			}

			bondEvent := NewEventBond(bondRewards, BondReturned, tx)
			if err := mgr.EventMgr().EmitEvent(ctx, bondEvent); err != nil {
				ctx.Logger().Error("fail to emit bond event", "error", err)
			}
		}

	}

	if nodeAcc.RequestedToLeave {
		// when node already request to leave , it can't come back , here means the node already unbond
		// so set the node to disabled status
		nodeAcc.UpdateStatus(NodeDisabled, common.BlockHeight(ctx))
	}
	if err := mgr.Keeper().SetNodeAccount(ctx, *nodeAcc); err != nil {
		ctx.Logger().Error(fmt.Sprintf("fail to save node account(%s)", nodeAcc), "error", err)
		return err
	}
	if err := mgr.Keeper().SetBondProviders(ctx, bp); err != nil {
		return ErrInternal(err, fmt.Sprintf("fail to save bond providers(%s)", bp.NodeAddress.String()))
	}

	// if err := subsidizePoolWithSlashBond(ctx, ygg, yggRune, slashRune, mgr); err != nil {
	// 	ctx.Logger().Error("fail to subsidize pool with slashed bond", "error", err)
	// 	return err
	// }

	// at this point , all coins in yggdrasil vault has been accounted for , and node already been slashed
	ygg.SubFunds(ygg.Coins)
	if err := mgr.Keeper().SetVault(ctx, ygg); err != nil {
		ctx.Logger().Error("fail to save yggdrasil vault", "error", err)
		return err
	}

	if err := mgr.Keeper().DeleteVault(ctx, ygg.PubKey); err != nil {
		return err
	}

	// Output bond events for the slashed and returned bond.
	if !slashRune.IsZero() {
		fakeTx := common.Tx{}
		fakeTx.ID = common.BlankTxID
		fakeTx.FromAddress = nodeAcc.BondAddress
		bondEvent := NewEventBond(slashRune, BondCost, fakeTx)
		if err := mgr.EventMgr().EmitEvent(ctx, bondEvent); err != nil {
			ctx.Logger().Error("fail to emit bond event", "error", err)
		}
	}
	return nil
}
