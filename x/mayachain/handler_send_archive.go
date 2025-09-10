package mayachain

import (
	"errors"
	"fmt"

	"github.com/cosmos/cosmos-sdk/x/gov/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
)

func (h SendHandler) validateV1(ctx cosmos.Context, msg MsgSend) error {
	if err := msg.ValidateBasic(); err != nil {
		return err
	}

	// check if we're sending to asgard, bond modules. If we are, forward to the native tx handler
	if msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(AsgardName)) || msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(BondName)) {
		return errors.New("cannot use MsgSend for Asgard or Bond transactions, use MsgDeposit instead")
	}

	return nil
}

func (h SendHandler) validateV87(ctx cosmos.Context, msg MsgSend) error {
	if err := msg.ValidateBasic(); err != nil {
		return err
	}

	// disallow sends to modules, they should only be interacted with via deposit messages
	if msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(AsgardName)) ||
		msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(BondName)) ||
		msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(ReserveName)) ||
		msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(ModuleName)) ||
		msg.ToAddress.Equals(h.mgr.Keeper().GetModuleAccAddress(MayaFund)) {
		return errors.New("cannot use MsgSend for Module transactions, use MsgDeposit instead")
	}

	accFounders, err := cosmos.AccAddressFromBech32(FOUNDERS)
	if err != nil {
		return errors.New("fail to get founders account")
	}

	ctx.Logger().Info("validateV87", "msg.FromAddress", msg.FromAddress, "accFounders", accFounders, "msg.Amount", msg.Amount, "msg.Amount.AmountOf(common.MayaNative.Native())", msg.Amount.AmountOf(common.MayaNative.Native()), "cosmos.ZeroInt()", cosmos.ZeroInt())
	if msg.FromAddress.Equals(accFounders) && msg.Amount.AmountOf(common.MayaNative.Native()).GT(cosmos.ZeroInt()) {
		return errors.New("cannot send maya from founders address")
	}

	return nil
}

func (h SendHandler) validateV110(ctx cosmos.Context, msg MsgSend) error {
	if err := msg.ValidateBasic(); err != nil {
		return err
	}

	// disallow sends to modules, they should only be interacted with via deposit messages
	if IsModuleAccAddress(h.mgr.Keeper(), msg.ToAddress) {
		return errors.New("cannot use MsgSend for Module transactions, use MsgDeposit instead")
	}

	accFounders, err := cosmos.AccAddressFromBech32(FOUNDERS)
	if err != nil {
		return errors.New("fail to get founders account")
	}

	ctx.Logger().Info("validateV87", "msg.FromAddress", msg.FromAddress, "accFounders", accFounders, "msg.Amount", msg.Amount, "msg.Amount.AmountOf(common.MayaNative.Native())", msg.Amount.AmountOf(common.MayaNative.Native()), "cosmos.ZeroInt()", cosmos.ZeroInt())
	if msg.FromAddress.Equals(accFounders) && msg.Amount.AmountOf(common.MayaNative.Native()).GT(cosmos.ZeroInt()) {
		return errors.New("cannot send maya from founders address")
	}

	return nil
}

func (h SendHandler) handleV1(ctx cosmos.Context, msg MsgSend) (*cosmos.Result, error) {
	haltHeight, err := h.mgr.Keeper().GetMimir(ctx, "HaltBASEChain")
	if err != nil {
		return nil, fmt.Errorf("failed to get mimir setting: %w", err)
	}
	if haltHeight > 0 && ctx.BlockHeight() > haltHeight {
		return nil, fmt.Errorf("mimir has halted MAYAChain transactions")
	}

	nativeTxFee, err := h.mgr.Keeper().GetMimir(ctx, constants.NativeTransactionFee.String())
	if err != nil || nativeTxFee < 0 {
		nativeTxFee = h.mgr.GetConstants().GetInt64Value(constants.NativeTransactionFee)
	}

	gas := common.NewCoin(common.BaseNative, cosmos.NewUint(uint64(nativeTxFee)))
	gasFee, err := gas.Native()
	if err != nil {
		return nil, ErrInternal(err, "fail to get gas fee")
	}

	totalCoins := cosmos.NewCoins(gasFee).Add(msg.Amount...)

	if !h.mgr.Keeper().HasCoins(ctx, msg.FromAddress, totalCoins) {
		return nil, cosmos.ErrInsufficientCoins(err, "insufficient funds")
	}

	// Calculate Maya Fund -->  gasFee = 90%, Maya Fund = 10%
	newGas, mayaGas := CalculateMayaFundPercentage(gas, h.mgr)

	// send newGas to reserve
	sdkErr := h.mgr.Keeper().SendFromAccountToModule(ctx, msg.FromAddress, ReserveName, common.NewCoins(newGas))
	if sdkErr != nil {
		return nil, fmt.Errorf("unable to send gas to reserve: %w", sdkErr)
	}

	// send corresponding fees to Maya Fund
	sdkErr = h.mgr.Keeper().SendFromAccountToModule(ctx, msg.FromAddress, MayaFund, common.NewCoins(mayaGas))
	if sdkErr != nil {
		return nil, fmt.Errorf("unable to send gas to maya fund: %w", sdkErr)
	}

	sdkErr = h.mgr.Keeper().SendCoins(ctx, msg.FromAddress, msg.ToAddress, msg.Amount)
	if sdkErr != nil {
		return nil, sdkErr
	}

	ctx.EventManager().EmitEvent(
		cosmos.NewEvent(
			cosmos.EventTypeMessage,
			cosmos.NewAttribute(cosmos.AttributeKeyModule, types.AttributeValueCategory),
		),
	)

	return &cosmos.Result{}, nil
}
