package static

import (
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/test/simulation/actors"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// Insolvency
////////////////////////////////////////////////////////////////////////////////////////

func Insolvency() *Actor {
	a := &Actor{
		Name: "Insolvency",
	}

	// check every chain
	for _, chain := range Chains {
		// skip XRD as we can't "steal" from router
		if chain.Equals(common.XRDChain) {
			continue
		}
		a.Children = append(
			a.Children, actors.NewInsolvencyActor(chain),
		)
	}

	return a
}
