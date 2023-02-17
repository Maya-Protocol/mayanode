package thorchain

import (
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/constants"
)

// isLiquidityAuction checks for the LiquidityAuction mimir attribute
func isLiquidityAuctionV1(ctx cosmos.Context, mgr Manager) bool {
	liquidityAuction, err := mgr.Keeper().GetMimir(ctx, constants.LiquidityAuction.String())
	if err == nil && (liquidityAuction > 0 && liquidityAuction >= common.BlockHeight(ctx)) {
		return true
	}
	return false
}

// canMsgInLiquidityAuction checks the given msg to decide it can be processed if the LiquidityAuction is enabled
func canMsgInLiquidityAuction(ctx cosmos.Context, msg cosmos.Msg, mgr Manager) bool {
	if isLiquidityAuction(ctx, mgr) {
		if _, isSwap := msg.(*MsgSwap); isSwap {
			return true
		}
	}
	return false
}
