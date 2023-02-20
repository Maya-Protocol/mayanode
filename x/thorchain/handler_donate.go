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
	switch {
	case version.GTE(semver.MustParse("1.90.0")):
		return h.validateV90(ctx, msg)
	case version.GTE(semver.MustParse("0.80.0")):
		return h.validateV80(ctx, msg)
	default:
		return errBadVersion
	}
}

func (h DonateHandler) validateV90(ctx cosmos.Context, msg MsgDonate) error {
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
		err = h.addLiquidityFromDonate(ctx, msg, pool)
		if err != nil {
			return ErrInternal(err, "fail to add liquidity with donate memo")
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

func (h DonateHandler) addLiquidityFromDonate(ctx cosmos.Context, msg MsgDonate, pool types.Pool) error {
	iterator := h.mgr.Keeper().GetLiquidityProviderIterator(ctx, msg.Asset)
	totalPendingAsset := pool.PendingInboundAsset

	defer iterator.Close()
	for ; iterator.Valid(); iterator.Next() {
		var lp LiquidityProvider
		h.mgr.Keeper().Cdc().MustUnmarshal(iterator.Value(), &lp)
		if !lp.PendingAsset.IsZero() && lp.NodeBondAddress.Empty() {
			baseAmount := common.GetSafeShare(lp.PendingAsset, totalPendingAsset, msg.RuneAmount)

			pool.PendingInboundAsset = common.SafeSub(pool.PendingInboundAsset, lp.PendingAsset)
			pool.BalanceRune = pool.BalanceRune.Add(baseAmount)
			pool.BalanceAsset = pool.BalanceAsset.Add(lp.PendingAsset)
			pool.LPUnits = pool.LPUnits.Add(baseAmount)

			if err := h.mgr.Keeper().SetPool(ctx, pool); err != nil {
				return ErrInternal(err, "fail to save pool")
			}

			lp.Units = baseAmount
			lp.RuneDepositValue = baseAmount
			lp.AssetDepositValue = lp.PendingAsset
			lp.PendingAsset = cosmos.ZeroUint()
			lp.PendingTxID = ""
			h.mgr.Keeper().SetLiquidityProvider(ctx, lp)

			evt := NewEventAddLiquidity(msg.Asset, baseAmount, lp.RuneAddress, baseAmount, lp.AssetDepositValue, msg.Tx.ID, lp.PendingTxID, lp.AssetAddress)
			if err := h.mgr.EventMgr().EmitEvent(ctx, evt); err != nil {
				return ErrInternal(err, "fail to emit add liquidity event")
			}
		}
	}
	return nil
}
