package thorchain

import (
	ctypes "github.com/cosmos/cosmos-sdk/types"
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	. "gopkg.in/check.v1"
)

type UtilTestSuite struct{}

var _ = Suite(&UtilTestSuite{})

func (s *UtilTestSuite) SetUpSuite(c *C) {}

func (s *UtilTestSuite) TestFromCosmosToThorchain(c *C) {
	// 5 RUNE, 8 decimals
	cosmosCoin := cosmos.NewCoin("rune", ctypes.NewInt(500000000))
	thorchainCoin, err := fromCosmosToThorchain(cosmosCoin)
	c.Assert(err, IsNil)

	// 5 RUNE, 8 decimals
	expectedThorchainAsset, err := common.NewAsset("RUNE.RUNE")
	c.Assert(err, IsNil)
	expectedThorchainAmount := ctypes.NewUint(500000000)
	c.Check(thorchainCoin.Asset.Equals(expectedThorchainAsset), Equals, true)
	c.Check(thorchainCoin.Amount.BigInt().Int64(), Equals, expectedThorchainAmount.BigInt().Int64())
	c.Check(thorchainCoin.Decimals, Equals, int64(8))
}

func (s *UtilTestSuite) TestFromThorchainToCosmos(c *C) {
	// 6 RUNE.RUNE, 8 decimals
	thorchainAsset, err := common.NewAsset("RUNE.RUNE")
	c.Assert(err, IsNil)
	thorchainCoin := common.Coin{
		Asset:    thorchainAsset,
		Amount:   cosmos.NewUint(600000000),
		Decimals: 8,
	}
	cosmosCoin, err := fromThorchainToCosmos(thorchainCoin)
	c.Assert(err, IsNil)

	// 6 rune, 8 decimals
	expectedCosmosDenom := "rune"
	expectedCosmosAmount := int64(600000000)
	c.Check(cosmosCoin.Denom, Equals, expectedCosmosDenom)
	c.Check(cosmosCoin.Amount.Int64(), Equals, expectedCosmosAmount)
}
