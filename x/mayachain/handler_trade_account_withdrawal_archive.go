package mayachain

import (
	"fmt"

	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
)

func (h TradeAccountWithdrawalHandler) validateV123(ctx cosmos.Context, msg MsgTradeAccountWithdrawal) error {
	tradeAccountsEnabled := h.mgr.Keeper().GetConfigInt64(ctx, constants.TradeAccountsEnabled)
	tradeAccountsWithdrawEnabled := h.mgr.Keeper().GetConfigInt64(ctx, constants.TradeAccountsWithdrawEnabled)
	if tradeAccountsEnabled <= 0 {
		return fmt.Errorf("trade accounts are disabled")
	}
	if tradeAccountsWithdrawEnabled <= 0 {
		ctx.Logger().Debug("Trade account withdrawals are disabled")
		return fmt.Errorf("trade accounts withdrawals are disabled")
	}
	return msg.ValidateBasicVersioned(h.mgr.GetVersion())
}
