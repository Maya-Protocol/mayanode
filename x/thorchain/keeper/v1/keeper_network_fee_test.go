package keeperv1

import (
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/constants"
)

type KeeperNetworkFeeSuite struct{}

var _ = Suite(&KeeperNetworkFeeSuite{})

func (KeeperNetworkFeeSuite) TestNetworkFee(c *C) {
	ctx, k := setupKeeperForTest(c)
	networkFee := NewNetworkFee(common.BNBChain, 1, 37500)
	c.Check(k.SaveNetworkFee(ctx, common.BNBChain, networkFee), IsNil)

	networkFee1 := NewNetworkFee(common.BNBChain, 0, 37500)
	c.Check(k.SaveNetworkFee(ctx, common.BNBChain, networkFee1), NotNil)

	networkFee2, err := k.GetNetworkFee(ctx, common.ETHChain)
	c.Check(err, IsNil)
	c.Check(networkFee2.Valid(), NotNil)
	c.Check(k.GetNetworkFeeIterator(ctx), NotNil)
	networkFee3, err := k.GetNetworkFee(ctx, common.BNBChain)
	c.Check(err, IsNil)
	c.Check(networkFee3.Valid(), IsNil)
}

func (KeeperNetworkFeeSuite) TestDistributeMayaFund(c *C) {
	ctx, k := setupKeeperForTest(c)

	// Mint MayaFund
	FundModule(c, ctx, k, MayaFund, 1)

	// Set Account for TestDistributeMayaFund
	addr1 := GetRandomBech32Addr()
	addr2 := GetRandomBech32Addr()
	acc1 := k.accountKeeper.NewAccountWithAddress(ctx, addr1)
	acc2 := k.accountKeeper.NewAccountWithAddress(ctx, addr2)

	// In/Out values
	amtAcc1 := (uint64)(75000000)
	amtAcc2 := (uint64)(25000000)

	// Add maya token to accounts -> acc1 = 75%, acc2 = 25%
	FundAccountMayaToken(c, ctx, k, acc1.GetAddress(), amtAcc1)
	FundAccountMayaToken(c, ctx, k, acc2.GetAddress(), amtAcc2)

	v := GetCurrentVersion()
	constantAccessor := constants.GetConstantValues(v)
	k.DistributeMayaFund(ctx, constantAccessor)

	// Get balances
	balAcc1 := k.GetBalance(ctx, acc1.GetAddress())
	balAcc2 := k.GetBalance(ctx, acc2.GetAddress())
	balMaya := k.GetBalance(ctx, k.GetModuleAccAddress(MayaFund))

	// Distribute MayaFund -> acc1 with 75% and acc2 with 25%
	for _, coin := range balAcc1 {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.Equal(cosmos.NewInt((int64)(amtAcc1))), Equals, true)
		}
	}
	for _, coin := range balAcc2 {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.Equal(cosmos.NewInt((int64)(amtAcc2))), Equals, true)
		}
	}

	// At the end the MayaFund should be left with 0 rune
	for _, coin := range balMaya {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.IsZero(), Equals, true)
		}
	}

	// In/Out values
	inAmt2 := (uint64)(987654300)
	amt2Acc1 := (uint64)(675000000)
	amt2Acc2 := (uint64)(225000000)
	outAmt2 := inAmt2 - (amt2Acc1 + amt2Acc2)

	// Mint MayaFund
	coin := common.NewCoin(common.BaseNative, cosmos.NewUint(inAmt2))
	err := k.MintToModule(ctx, ModuleName, coin)
	c.Assert(err, IsNil)
	err = k.SendFromModuleToModule(ctx, ModuleName, MayaFund, common.NewCoins(coin))
	c.Assert(err, IsNil)

	k.DistributeMayaFund(ctx, constantAccessor)

	// Get balances
	balAcc1 = k.GetBalance(ctx, acc1.GetAddress())
	balAcc2 = k.GetBalance(ctx, acc2.GetAddress())
	balMaya = k.GetBalance(ctx, k.GetModuleAccAddress(MayaFund))

	// Distribute MayaFund -> acc1 with 75% and acc2 with 25%
	for _, coin := range balAcc1 {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.Equal(cosmos.NewInt((int64)(amtAcc1+amt2Acc1))), Equals, true)
		}
	}
	for _, coin := range balAcc2 {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.Equal(cosmos.NewInt((int64)(amtAcc2+amt2Acc2))), Equals, true)
		}
	}

	// At the end the MayaFund should be left with 876,543 rune
	for _, coin := range balMaya {
		if coin.GetDenom() == common.BaseNative.Native() {
			c.Assert(coin.Amount.Equal(cosmos.NewInt((int64)(outAmt2))), Equals, true)
		}
	}
}
