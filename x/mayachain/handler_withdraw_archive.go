package mayachain

import (
	"fmt"

	"github.com/hashicorp/go-multierror"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
)

func (h WithdrawLiquidityHandler) validateV96(ctx cosmos.Context, msg MsgWithdrawLiquidity) error {
	if err := msg.ValidateBasic(); err != nil {
		return errWithdrawFailValidation
	}

	pool, err := h.mgr.Keeper().GetPool(ctx, msg.Asset)
	if err != nil {
		errMsg := fmt.Sprintf("fail to get pool(%s)", msg.Asset)
		return ErrInternal(err, errMsg)
	}

	if err := pool.EnsureValidPoolStatus(&msg); err != nil {
		return multierror.Append(errInvalidPoolStatus, err)
	}

	// when ragnarok kicks off,  all pool will be set PoolStaged , the ragnarok tx's hash will be common.BlankTxID
	if pool.Status != PoolAvailable && !msg.WithdrawalAsset.IsEmpty() && !msg.Tx.ID.Equals(common.BlankTxID) {
		return fmt.Errorf("cannot specify a withdrawal asset while the pool is not available")
	}

	if isChainHalted(ctx, h.mgr, msg.Asset.Chain) || isLPPaused(ctx, msg.Asset.Chain, h.mgr) {
		return fmt.Errorf("unable to withdraw liquidity while chain is halted or paused LP actions")
	}

	// If liquidity provider is a bond provider. disallow withdraw until unbonded.
	lp, err := h.mgr.Keeper().GetLiquidityProvider(ctx, msg.Asset, msg.WithdrawAddress)
	if err != nil {
		return multierror.Append(errFailGetLiquidityProvider, err)
	}

	// if it's a symmetric lp and the from address is the external
	// chain, the lp should've sent the base address in order to withdraw
	// otherwise it's just an asymmetric lp withdrawing
	if !lp.CacaoAddress.IsEmpty() && !msg.Tx.Chain.Equals(common.BASEChain) && !lp.CacaoAddress.Equals(msg.WithdrawAddress) {
		return errWithdrawLiquidityMismatchAddr
	}

	// only allows to withdraw bond provider when we're in ragnarok
	if lp.IsLiquidityBondProvider() && !msg.WithdrawalAsset.IsEmpty() && !msg.Tx.ID.Equals(common.BlankTxID) {
		return fmt.Errorf("unable to withdraw while bonded")
	}

	return nil
}
