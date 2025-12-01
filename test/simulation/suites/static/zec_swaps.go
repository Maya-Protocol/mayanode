package static

import (
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/test/simulation/actors"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// ZecSwaps
////////////////////////////////////////////////////////////////////////////////////////

func ZecSwapsLegacy() *Actor {
	a := &Actor{
		Name: "ZecSwaps",
	}

	// test swaps from ZEC shielded to L1 & CACAO (Z->T->L1/CACAO)
	for _, zecAddressKind := range []zec.AddressKind{zec.Sapling, zec.Orchard} {
		for _, destinationChain := range append([]common.Chain{common.BASEChain}, Chains...) { // include CACAO as well
			// skip swap to self
			if destinationChain.Equals(common.ZECChain) {
				continue
			}

			a.Children = append(
				a.Children,
				actors.NewZECShieldedSwapActor(destinationChain.GetGasAsset(), zecAddressKind, true), // use Legacy Memo
			)
		}
	}

	return a
}

func ZecSwaps() *Actor {
	a := &Actor{
		Name: "ZecSwaps",
	}

	// test swaps from ZEC shielded to L1 & CACAO (Z->T->L1/CACAO)
	for _, zecAddressKind := range []zec.AddressKind{zec.Sapling, zec.Orchard} {
		for _, destinationChain := range append([]common.Chain{common.BASEChain}, Chains...) { // include CACAO as well
			// skip swap to self
			if destinationChain.Equals(common.ZECChain) {
				continue
			}

			a.Children = append(
				a.Children,
				actors.NewZECShieldedSwapActor(destinationChain.GetGasAsset(), zecAddressKind, false), // don't use Legacy Memo
			)
		}
	}

	// Test transparent swaps to TEX
	// check every gas asset swap route
	for _, sourceChain := range Chains {
		// skip swap from self
		if sourceChain.Equals(common.ZECChain) {
			continue
		}
		a.Children = append(
			a.Children,
			actors.NewZECSwapToTEXActor(sourceChain.GetGasAsset()),
		)
	}

	// Test TEX/UA refund
	for _, destChain := range Chains {
		// skip swap to self
		if destChain.Equals(common.ZECChain) {
			continue
		}
		// Test one swap from Shielded address with TEX refund address
		a.Children = append(a.Children, actors.NewZECSwapTEXorUARefundActor(destChain.GetGasAsset(), zec.TEX))
		a.Children = append(a.Children, actors.NewZECSwapTEXorUARefundActor(destChain.GetGasAsset(), zec.Unified))
		break
	}

	return a
}
