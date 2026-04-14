package common

import (
	"github.com/btcsuite/btcd/chaincfg"
	dashchaincfg "gitlab.com/mayachain/dashd-go/chaincfg"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	btypes "gitlab.com/thorchain/binance-sdk/common/types"
	. "gopkg.in/check.v1"
)

type ChainSuite struct{}

var _ = Suite(&ChainSuite{})

func (s ChainSuite) TestChain(c *C) {
	bnbChain, err := NewChain("bnb")
	c.Assert(err, IsNil)
	c.Check(bnbChain.Equals(BNBChain), Equals, true)
	c.Check(bnbChain.IsBNB(), Equals, true)
	c.Check(bnbChain.IsEmpty(), Equals, false)
	c.Check(bnbChain.String(), Equals, "BNB")

	_, err = NewChain("B") // too short
	c.Assert(err, NotNil)

	chains := Chains{"BNB", "BNB", "BTC"}
	c.Check(chains.Has("BTC"), Equals, true)
	c.Check(chains.Has("ETH"), Equals, false)
	uniq := chains.Distinct()
	c.Assert(uniq, HasLen, 2)

	algo := bnbChain.GetSigningAlgo()
	c.Assert(algo, Equals, SigningAlgoSecp256k1)

	c.Assert(BNBChain.GetGasAsset(), Equals, BNBAsset)
	c.Assert(BTCChain.GetGasAsset(), Equals, BTCAsset)
	c.Assert(ETHChain.GetGasAsset(), Equals, ETHAsset)
	c.Assert(DASHChain.GetGasAsset(), Equals, DASHAsset)
	c.Assert(XRDChain.GetGasAsset(), Equals, XRDAsset)
	c.Assert(ZECChain.GetGasAsset(), Equals, ZECAsset)
	c.Assert(EmptyChain.GetGasAsset(), Equals, EmptyAsset)

	c.Assert(BNBChain.AddressPrefix(MockNet), Equals, btypes.TestNetwork.Bech32Prefixes())
	c.Assert(BNBChain.AddressPrefix(TestNet), Equals, btypes.TestNetwork.Bech32Prefixes())
	c.Assert(BNBChain.AddressPrefix(MainNet), Equals, btypes.ProdNetwork.Bech32Prefixes())
	c.Assert(BNBChain.AddressPrefix(StageNet), Equals, btypes.ProdNetwork.Bech32Prefixes())

	c.Assert(BTCChain.AddressPrefix(MockNet), Equals, chaincfg.RegressionNetParams.Bech32HRPSegwit)
	c.Assert(BTCChain.AddressPrefix(TestNet), Equals, chaincfg.TestNet3Params.Bech32HRPSegwit)
	c.Assert(BTCChain.AddressPrefix(MainNet), Equals, chaincfg.MainNetParams.Bech32HRPSegwit)
	c.Assert(BTCAsset.Chain.AddressPrefix(StageNet), Equals, chaincfg.MainNetParams.Bech32HRPSegwit)

	c.Assert(DASHChain.AddressPrefix(MockNet), Equals, dashchaincfg.RegressionNetParams.Bech32HRPSegwit)
	c.Assert(DASHChain.AddressPrefix(TestNet), Equals, dashchaincfg.TestNet3Params.Bech32HRPSegwit)
	c.Assert(DASHChain.AddressPrefix(MainNet), Equals, dashchaincfg.MainNetParams.Bech32HRPSegwit)
	c.Assert(DASHChain.AddressPrefix(StageNet), Equals, dashchaincfg.MainNetParams.Bech32HRPSegwit)

	c.Assert(XRDChain.AddressPrefix(MockNet), Equals, "account_loc")
	c.Assert(XRDChain.AddressPrefix(TestNet), Equals, "account_tdx_22_")
	c.Assert(XRDChain.AddressPrefix(StageNet), Equals, "account_rdx")
	c.Assert(XRDChain.AddressPrefix(MainNet), Equals, "account_rdx")

	c.Assert(ZECChain.AddressPrefix(MockNet), Equals, "tm")
	c.Assert(ZECChain.AddressPrefix(TestNet), Equals, "tm")
	c.Assert(ZECChain.AddressPrefix(MainNet), Equals, "t")
	c.Assert(ZECChain.AddressPrefix(StageNet), Equals, "t")

	c.Assert(ADAChain.AddressPrefix(MockNet), Equals, "addr_test1")
	c.Assert(ADAChain.AddressPrefix(TestNet), Equals, "addr_test1")
	c.Assert(ADAChain.AddressPrefix(MainNet), Equals, "addr1")
	c.Assert(ADAChain.AddressPrefix(StageNet), Equals, "addr1")

	// Test GetGasUnits
	gasUnits, gasRateUnitsPerOne := BTCChain.GetGasUnits()
	c.Assert(gasUnits, Equals, "satsperbyte")
	c.Assert(gasRateUnitsPerOne.String(), Equals, cosmos.NewUint(1e8).String())
	c.Assert(BTCChain.GetGasAssetDecimal(), Equals, int64(cosmos.DefaultCoinDecimals))

	gasUnits, gasRateUnitsPerOne = ARBChain.GetGasUnits()
	c.Assert(gasUnits, Equals, "centigwei")
	c.Assert(gasRateUnitsPerOne.String(), Equals, cosmos.NewUint(1e11).String())
	c.Assert(ARBChain.GetGasAssetDecimal(), Equals, int64(cosmos.DefaultCoinDecimals))

	gasUnits, gasRateUnitsPerOne = XRDChain.GetGasUnits()
	c.Assert(gasUnits, Equals, "attoxrdpercostunit")
	c.Assert(gasRateUnitsPerOne.String(), Equals, cosmos.NewUint(1e18).String())
	c.Assert(XRDChain.GetGasAssetDecimal(), Equals, int64(cosmos.DefaultCoinDecimals))

	gasUnits, gasRateUnitsPerOne = ZECChain.GetGasUnits()
	c.Assert(gasUnits, Equals, "satsperbyte")
	c.Assert(gasRateUnitsPerOne.String(), Equals, cosmos.NewUint(1e8).String())
	c.Assert(ZECChain.GetGasAssetDecimal(), Equals, int64(cosmos.DefaultCoinDecimals))
}
