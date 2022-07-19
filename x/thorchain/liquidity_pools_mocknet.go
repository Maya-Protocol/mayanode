//go:build mocknet
// +build mocknet

package thorchain

import (
	"gitlab.com/mayachain/thornode/common"
)

var LIQUIDITY_POOLS = common.Assets{
	common.BTCAsset,
	common.BNBAsset,
}
