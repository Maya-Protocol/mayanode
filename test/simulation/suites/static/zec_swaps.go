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

	// test swaps from ZEC shielded (transparent amount + shielded memo) to L1 & CACAO (Z->T->L1/CACAO)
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

	// Test TEX/UA/Shielded refunds
	for _, destChain := range Chains {
		// skip swap to self
		if destChain.Equals(common.ZECChain) {
			continue
		}
		// Test swap from Shielded address with all kinds of refund addresses
		a.Children = append(a.Children,
			actors.NewZECRefundActor(destChain.GetGasAsset(), TEX),
			actors.NewZECRefundActor(destChain.GetGasAsset(), Sapling),
			actors.NewZECRefundActor(destChain.GetGasAsset(), Unified),
			actors.NewZECRefundActor(destChain.GetGasAsset(), UAOrchardSapling),
			actors.NewZECRefundActor(destChain.GetGasAsset(), UASaplingOnly),
		)
	}

	// Swaps to various ZEC address kinds (Transparent, TEX, Sapling, Unified, UAOrchardSapling, UASaplingOnly)
	for _, zecExAddressKind := range []ZECAddressKindExtended{Transparent, TEX, Sapling, Unified, UAOrchardSapling, UASaplingOnly} {
		for _, sourceChain := range Chains {
			// skip swap from self
			if sourceChain.Equals(common.ZECChain) {
				continue
			}
			// skip long memo address kinds on utxo chains
			if zecExAddressKind != Transparent && zecExAddressKind != TEX && (sourceChain.Equals(common.BTCChain) || sourceChain.Equals(common.DASHChain)) {
				continue
			}
			// skip long memo address kinds on ARB as well (fee error)
			if zecExAddressKind != Transparent && zecExAddressKind != TEX && sourceChain.Equals(common.ARBChain) {
				continue
			}
			a.Children = append(
				a.Children,
				actors.NewZECSwapToZECKindActor(sourceChain.GetGasAsset(), zecExAddressKind),
			)
		}
	}

	return a
}
