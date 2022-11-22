package thorchain

import (
	"fmt"

	"github.com/blang/semver"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/x/thorchain/types"
)

// DonateHandler is to handle donate message
type DonateHandler struct {
	mgr Manager
}

// NewDonateHandler create a new instance of DonateHandler
func NewDonateHandler(mgr Manager) DonateHandler {
	return DonateHandler{
		mgr: mgr,
	}
}

// Run is the main entry point to execute donate logic
func (h DonateHandler) Run(ctx cosmos.Context, m cosmos.Msg) (*cosmos.Result, error) {
	msg, ok := m.(*MsgDonate)
	if !ok {
		return nil, errInvalidMessage
	}
	ctx.Logger().Info("receive msg donate", "tx_id", msg.Tx.ID)
	if err := h.validate(ctx, *msg); err != nil {
		ctx.Logger().Error("msg donate failed validation", "error", err)
		return nil, err
	}
	if err := h.handle(ctx, *msg); err != nil {
		ctx.Logger().Error("fail to process msg donate", "error", err)
		return nil, err
	}
	return &cosmos.Result{}, nil
}

func (h DonateHandler) validate(ctx cosmos.Context, msg MsgDonate) error {
	version := h.mgr.GetVersion()
	if version.GTE(semver.MustParse("0.80.0")) {
		return h.validateV80(ctx, msg)
	}
	return errBadVersion
}

func (h DonateHandler) validateV80(ctx cosmos.Context, msg MsgDonate) error {
	if err := msg.ValidateBasic(); err != nil {
		return err
	}
	if msg.Asset.IsSyntheticAsset() {
		ctx.Logger().Error("asset cannot be synth", "error", errInvalidMessage)
		return errInvalidMessage
	}
	if isLiquidityAuction(ctx, h.mgr) {
		pool, err := h.mgr.Keeper().GetPool(ctx, msg.Asset)
		if err != nil {
			return ErrInternal(err, fmt.Sprintf("fail to get pool(%s)", msg.Asset))
		}

		if pool.Status != PoolAvailable {
			return errInvalidPoolStatus
		}
	}
	return nil
}

// handle process MsgDonate, MsgDonate add asset and RUNE to the asset pool
// it simply increase the pool asset/RUNE balance but without taking any of the pool units
func (h DonateHandler) handle(ctx cosmos.Context, msg MsgDonate) error {
	version := h.mgr.GetVersion()
	if version.GTE(semver.MustParse("0.1.0")) {
		return h.handleV1(ctx, msg)
	}
	return errBadVersion
}

func (h DonateHandler) handleV1(ctx cosmos.Context, msg MsgDonate) error {
	pool, err := h.mgr.Keeper().GetPool(ctx, msg.Asset)
	if err != nil {
		return ErrInternal(err, fmt.Sprintf("fail to get pool for (%s)", msg.Asset))
	}
	if pool.Asset.IsEmpty() {
		return cosmos.ErrUnknownRequest(fmt.Sprintf("pool %s not exist", msg.Asset.String()))
	}

	if isLiquidityAuction(ctx, h.mgr) {
		var lps LiquidityProviders
		iterator := h.mgr.Keeper().GetLiquidityProviderIterator(ctx, msg.Asset)
		defer iterator.Close()
		for ; iterator.Valid(); iterator.Next() {
			var lp LiquidityProvider
			h.mgr.Keeper().Cdc().MustUnmarshal(iterator.Value(), &lp)
			if !lp.PendingAsset.IsZero() {
				lps = append(lps, lp)
			}
		}

		for _, lp := range lps {
			err = h.addLiquidityFromDonate(ctx, msg, pool, lp)
			if err != nil {
				return ErrInternal(err, "fail to add liquidity with donate memo")
			}
		}
	} else {
		pool.BalanceAsset = pool.BalanceAsset.Add(msg.AssetAmount)
		pool.BalanceRune = pool.BalanceRune.Add(msg.RuneAmount)

		if err := h.mgr.Keeper().SetPool(ctx, pool); err != nil {
			return ErrInternal(err, fmt.Sprintf("fail to set pool(%s)", pool))
		}
	}

	// emit event
	donateEvt := NewEventDonate(pool.Asset, msg.Tx)
	if err := h.mgr.EventMgr().EmitEvent(ctx, donateEvt); err != nil {
		return cosmos.Wrapf(errFailSaveEvent, "fail to save donate events: %w", err)
	}
	return nil
}

func (h DonateHandler) addLiquidityFromDonate(ctx cosmos.Context, msg MsgDonate, pool types.Pool, su types.LiquidityProvider) error {
	ver := h.mgr.Keeper().GetLowestActiveVersion(ctx)
	synthSupply := h.mgr.Keeper().GetTotalSupply(ctx, pool.Asset.GetSyntheticAsset())
	originalUnits := pool.CalcUnits(ver, synthSupply)

	pendingAssetAmt := su.PendingAsset
	pendingRuneAmt := common.GetSafeShare(pendingAssetAmt, pool.PendingInboundAsset, msg.RuneAmount)

	pool.PendingInboundRune = common.SafeSub(pool.PendingInboundRune, su.PendingRune)
	pool.PendingInboundAsset = common.SafeSub(pool.PendingInboundAsset, su.PendingAsset)
	su.PendingAsset = cosmos.ZeroUint()
	su.PendingRune = cosmos.ZeroUint()
	su.PendingTxID = ""

	ctx.Logger().Info("pre add liquidity", "pool", pool.Asset, "rune", pool.BalanceRune, "asset", pool.BalanceAsset, "LP units", pool.LPUnits, "synth units", pool.SynthUnits)

	balanceRune := pool.BalanceRune
	balanceAsset := pool.BalanceAsset

	oldPoolUnits := pool.GetPoolUnits()
	newPoolUnits, liquidityUnits, err := calculatePoolUnitsV1(oldPoolUnits, balanceRune, balanceAsset, pendingRuneAmt, pendingAssetAmt)
	if err != nil {
		return ErrInternal(err, "fail to calculate pool unit")
	}
	ctx.Logger().Info("current pool status", "pool units", newPoolUnits, "liquidity units", liquidityUnits)
	poolRune := balanceRune.Add(pendingRuneAmt)
	poolAsset := balanceAsset.Add(pendingAssetAmt)
	pool.LPUnits = pool.LPUnits.Add(liquidityUnits)
	pool.BalanceRune = poolRune
	pool.BalanceAsset = poolAsset
	ctx.Logger().Info("post add liquidity", "pool", pool.Asset, "rune", pool.BalanceRune, "asset", pool.BalanceAsset, "LP units", pool.LPUnits, "synth units", pool.SynthUnits, "add liquidity units", liquidityUnits)
	if pool.BalanceRune.IsZero() || pool.BalanceAsset.IsZero() {
		return ErrInternal(err, "pool cannot have zero rune or asset balance")
	}
	if err := h.mgr.Keeper().SetPool(ctx, pool); err != nil {
		return ErrInternal(err, "fail to save pool")
	}
	if originalUnits.IsZero() && !pool.GetPoolUnits().IsZero() {
		poolEvent := NewEventPool(pool.Asset, pool.Status)
		if err := h.mgr.EventMgr().EmitEvent(ctx, poolEvent); err != nil {
			ctx.Logger().Error("fail to emit pool event", "error", err)
		}
	}

	su.Units = su.Units.Add(liquidityUnits)
	if pool.Status == PoolAvailable {
		if su.AssetDepositValue.IsZero() && su.RuneDepositValue.IsZero() {
			su.RuneDepositValue = common.GetSafeShare(su.Units, pool.GetPoolUnits(), pool.BalanceRune)
			su.AssetDepositValue = common.GetSafeShare(su.Units, pool.GetPoolUnits(), pool.BalanceAsset)
		} else {
			su.RuneDepositValue = su.RuneDepositValue.Add(common.GetSafeShare(liquidityUnits, pool.GetPoolUnits(), pool.BalanceRune))
			su.AssetDepositValue = su.AssetDepositValue.Add(common.GetSafeShare(liquidityUnits, pool.GetPoolUnits(), pool.BalanceAsset))
		}
		// Recalculate bond provided to node if lp is bonder
		if LiquidityPools.Contains(pool.Asset) && !su.NodeBondAddress.Empty() {
			na, err := h.mgr.Keeper().GetNodeAccount(ctx, su.NodeBondAddress)
			if err != nil {
				ctx.Logger().Error("fail to get bonded node account of LP %s", su.RuneAddress)
			}

			bp, err := h.mgr.Keeper().GetBondProviders(ctx, su.NodeBondAddress)
			if err != nil {
				ctx.Logger().Error("fail to get bonded providers for node account of LP %s", su.RuneAddress)
			}

			addedUnits := su.Units.Sub(originalUnits)
			addedBond := common.GetSafeShare(addedUnits, pool.LPUnits, pool.BalanceRune)
			bondEvent := NewEventBond(addedBond, BondPaid, msg.Tx)
			na.Bond = na.Bond.Add(addedBond)

			from, err := su.RuneAddress.AccAddress()
			if err != nil {
				ctx.Logger().Error("fail to get lp account", "error", err)
			}

			if bp.Has(from) {
				bp.BondLiquidity(from)
			}

			if err := h.mgr.EventMgr().EmitEvent(ctx, bondEvent); err != nil {
				ctx.Logger().Error("fail to emit bond event", "error", err)
			}

			if err := h.mgr.Keeper().SetNodeAccount(ctx, na); err != nil {
				return ErrInternal(err, fmt.Sprintf("fail to save node account(%s)", na.String()))
			}

			if err := h.mgr.Keeper().SetBondProviders(ctx, bp); err != nil {
				return ErrInternal(err, fmt.Sprintf("fail to save bond providers(%s)", bp.NodeAddress.String()))
			}
		}
	}
	h.mgr.Keeper().SetLiquidityProvider(ctx, su)

	// get tx hashes
	runeTxID := msg.Tx.ID
	assetTxID := msg.Tx.ID
	if msg.RuneAmount.IsZero() {
		runeTxID = su.PendingTxID
	} else {
		assetTxID = su.PendingTxID
	}

	evt := NewEventAddLiquidity(msg.Asset, liquidityUnits, su.RuneAddress, pendingRuneAmt, pendingAssetAmt, runeTxID, assetTxID, su.AssetAddress)
	if err := h.mgr.EventMgr().EmitEvent(ctx, evt); err != nil {
		return ErrInternal(err, "fail to emit add liquidity event")
	}
	return nil
}
