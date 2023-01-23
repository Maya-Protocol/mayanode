package keeperv1

import (
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	cosmos "gitlab.com/mayachain/thornode/common/cosmos"
)

type KeeperLiquidityProviderSuite struct{}

var _ = Suite(&KeeperLiquidityProviderSuite{})

func (mas *KeeperLiquidityProviderSuite) SetUpSuite(c *C) {
	SetupConfigForTest()
}

func (s *KeeperLiquidityProviderSuite) TestLiquidityProvider(c *C) {
	ctx, k := setupKeeperForTest(c)
	asset := common.BNBAsset

	lp, err := k.GetLiquidityProvider(ctx, asset, GetRandomBASEAssetAddress())
	c.Assert(err, IsNil)
	c.Check(lp.PendingRune, NotNil)
	c.Check(lp.Units, NotNil)

	lp = LiquidityProvider{
		Asset:        asset,
		Units:        cosmos.NewUint(12),
		RuneAddress:  GetRandomBASEAssetAddress(),
		AssetAddress: GetRandomBTCAddress(),
	}
	k.SetLiquidityProvider(ctx, lp)
	lp, err = k.GetLiquidityProvider(ctx, asset, lp.RuneAddress)
	c.Assert(err, IsNil)
	c.Check(lp.Asset.Equals(asset), Equals, true)
	c.Check(lp.Units.Equal(cosmos.NewUint(12)), Equals, true)
	iter := k.GetLiquidityProviderIterator(ctx, common.BNBAsset)
	c.Check(iter, NotNil)
	iter.Close()
	k.RemoveLiquidityProvider(ctx, lp)
}

func (KeeperTestSuite) TestCalcLPLiquidityBond(c *C) {
	ctx, k := setupKeeperForTest(c)
	assets := common.Assets{common.BNBAsset, common.BTCAsset}

	// Empty address
	liquidityBond, err := k.CalcLPLiquidityBond(ctx, common.NoAddress)
	c.Assert(err, IsNil)
	c.Assert(liquidityBond.Uint64(), Equals, cosmos.ZeroUint().Uint64())

	lp := GetRandomBASEAssetAddress()

	bnbLP := LiquidityProvider{
		Asset:        assets[0],
		Units:        cosmos.NewUint(10),
		RuneAddress:  lp,
		AssetAddress: GetRandomBTCAddress(),
	}
	btcLP := LiquidityProvider{
		Asset:        assets[1],
		Units:        cosmos.NewUint(10),
		RuneAddress:  lp,
		AssetAddress: GetRandomBTCAddress(),
	}

	k.SetLiquidityProvider(ctx, bnbLP)
	k.SetLiquidityProvider(ctx, btcLP)

	bnbLP, err = k.GetLiquidityProvider(ctx, assets[0], bnbLP.RuneAddress)
	c.Assert(err, IsNil)
	btcLP, err = k.GetLiquidityProvider(ctx, assets[1], btcLP.RuneAddress)
	c.Assert(err, IsNil)

	bnbPool := Pool{
		Asset:        assets[0],
		BalanceRune:  cosmos.NewUint(100 * common.One),
		BalanceAsset: cosmos.NewUint(100 * common.One),
		LPUnits:      cosmos.NewUint(100),
		Status:       PoolAvailable,
	}
	err = k.SetPool(ctx, bnbPool)
	c.Assert(err, IsNil)

	liquidityBond, err = k.CalcLPLiquidityBond(ctx, bnbLP.RuneAddress)
	c.Assert(err, IsNil)
	c.Check(liquidityBond.Equal(cosmos.NewUint(20*common.One)), Equals, true)
}
