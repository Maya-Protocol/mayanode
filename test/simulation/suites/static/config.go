package static

import "gitlab.com/mayachain/mayanode/common"

////////////////////////////////////////////////////////////////////////////////////////
// Config
////////////////////////////////////////////////////////////////////////////////////////

var Chains = []common.Chain{
	common.ARBChain,
	common.ADAChain,
	common.BTCChain,
	common.DASHChain,
	common.ETHChain,
	// common.KUJIChain, // Removed from simulation tests
	common.THORChain,
	common.XRDChain, // Radix enabled for simulation tests
	common.ZECChain,
}
