package static

import (
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/test/simulation/actors"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

func ZecMemoLimits() *Actor {
	a := &Actor{
		Name: "ZEC Memo Limits",
	}

	orchard := zec.Orchard
	transparent := zec.Transparent
	unified := zec.Unified

	// ZEC transparent -> BTC (baseline success)
	a.Children = append(a.Children,
		actors.NewZECMemoLimitSwapActor(common.ZECAsset, common.BTCAsset, nil, 0, false),
	)

	// ZEC shielded -> BTC (short success, long refunded)
	a.Children = append(a.Children,
		actors.NewZECMemoShieldedSwapActor(common.BTCAsset, orchard, 0, false),
		actors.NewZECMemoShieldedSwapActor(common.BTCAsset, orchard, 64, true),
		actors.NewZECMemoShieldedSwapActorWithRefund(common.BTCAsset, orchard, 64, true, zec.Transparent),
	)

	// ZEC shielded -> ETH (short + long success)
	a.Children = append(a.Children,
		actors.NewZECMemoShieldedSwapActor(common.ETHChain.GetGasAsset(), orchard, 0, false),
		actors.NewZECMemoShieldedSwapActor(common.ETHChain.GetGasAsset(), orchard, 200, false),
	)

	// ETH -> ZEC transparent (happy + refund on long memo)
	a.Children = append(a.Children,
		actors.NewZECMemoLimitSwapActor(common.ETHChain.GetGasAsset(), common.ZECAsset, &transparent, 0, false),
		actors.NewZECMemoLimitSwapActor(common.ETHChain.GetGasAsset(), common.ZECAsset, &transparent, 64, true),
	)

	// ETH -> ZEC shielded (short + long success)
	a.Children = append(a.Children,
		actors.NewZECMemoLimitSwapActor(common.ETHChain.GetGasAsset(), common.ZECAsset, &unified, 0, false),
		actors.NewZECMemoLimitSwapActor(common.ETHChain.GetGasAsset(), common.ZECAsset, &unified, 200, false),
	)

	return a
}
