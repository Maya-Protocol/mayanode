//go:build !mocknet && !stagenet
// +build !mocknet,!stagenet

package thorchain

import (
	"gitlab.com/mayachain/thornode/common"
)

var LIQUIDITY_POOLS = common.Assets{
	common.BTCAsset,
}
