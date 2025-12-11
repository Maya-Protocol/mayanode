package keeperv1

import (
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
)

type KeeperOutboundFeesSuite struct{}

var _ = Suite(&KeeperOutboundFeesSuite{})

func (s *KeeperOutboundFeesSuite) TestOutboundCacaoRecords(c *C) {
	ctx, k := setupKeeperForTest(c)

	// Nothing set returns 0.
	feeWithheldCacao, err := k.GetOutboundFeeWithheldCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err := k.GetOutboundFeeSpentCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "0")
	c.Check(feeSpentCacao.String(), Equals, "0")

	// Adding sets.
	err = k.AddToOutboundFeeWithheldCacao(ctx, common.BTCAsset, cosmos.NewUint(uint64(200)))
	c.Assert(err, IsNil)
	err = k.AddToOutboundFeeSpentCacao(ctx, common.BTCAsset, cosmos.NewUint(uint64(100)))
	c.Assert(err, IsNil)

	feeWithheldCacao, err = k.GetOutboundFeeWithheldCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err = k.GetOutboundFeeSpentCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "200")
	c.Check(feeSpentCacao.String(), Equals, "100")

	// Adding again adds.
	err = k.AddToOutboundFeeWithheldCacao(ctx, common.BTCAsset, cosmos.NewUint(uint64(400)))
	c.Assert(err, IsNil)
	err = k.AddToOutboundFeeSpentCacao(ctx, common.BTCAsset, cosmos.NewUint(uint64(300)))
	c.Assert(err, IsNil)

	feeWithheldCacao, err = k.GetOutboundFeeWithheldCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err = k.GetOutboundFeeSpentCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "600")
	c.Check(feeSpentCacao.String(), Equals, "400")

	// Set values are distinct by Asset.
	feeWithheldCacao, err = k.GetOutboundFeeWithheldCacao(ctx, common.ETHAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err = k.GetOutboundFeeSpentCacao(ctx, common.ETHAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "0")
	c.Check(feeSpentCacao.String(), Equals, "0")

	err = k.AddToOutboundFeeWithheldCacao(ctx, common.ETHAsset, cosmos.NewUint(uint64(50)))
	c.Assert(err, IsNil)
	err = k.AddToOutboundFeeSpentCacao(ctx, common.BTCAsset, cosmos.NewUint(uint64(30)))
	c.Assert(err, IsNil)
	feeWithheldCacao, err = k.GetOutboundFeeWithheldCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err = k.GetOutboundFeeSpentCacao(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "600")
	c.Check(feeSpentCacao.String(), Equals, "430")

	feeWithheldCacao, err = k.GetOutboundFeeWithheldCacao(ctx, common.ETHAsset)
	c.Assert(err, IsNil)
	feeSpentCacao, err = k.GetOutboundFeeSpentCacao(ctx, common.ETHAsset)
	c.Assert(err, IsNil)
	c.Check(feeWithheldCacao.String(), Equals, "50")
	c.Check(feeSpentCacao.String(), Equals, "0")
}
