package thorchain

import (
	"errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	se "github.com/cosmos/cosmos-sdk/types/errors"
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/constants"
	"gitlab.com/mayachain/thornode/x/thorchain/keeper"
)

type HandlerDonateSuite struct{}

var _ = Suite(&HandlerDonateSuite{})

type HandlerDonateTestHelper struct {
	keeper.Keeper
	failToGetPool  bool
	failToSavePool bool
	lps            map[common.Address]uint64
	mimir          map[string]int64
}

func NewHandlerDonateTestHelper(k keeper.Keeper) *HandlerDonateTestHelper {
	return &HandlerDonateTestHelper{
		Keeper: k,
		mimir:  make(map[string]int64),
		lps:    make(map[common.Address]uint64),
	}
}

func (h *HandlerDonateTestHelper) GetPool(ctx cosmos.Context, asset common.Asset) (Pool, error) {
	if h.failToGetPool {
		return NewPool(), errKaboom
	}
	return h.Keeper.GetPool(ctx, asset)
}

func (h *HandlerDonateTestHelper) SetPool(ctx cosmos.Context, p Pool) error {
	if h.failToSavePool {
		return errKaboom
	}
	return h.Keeper.SetPool(ctx, p)
}

func (h *HandlerDonateTestHelper) GetMimir(_ sdk.Context, key string) (int64, error) {
	v, ok := h.mimir[key]
	if !ok {
		return -1, nil
	}
	return v, nil
}

func getLPs(c *C, k keeper.Keeper, ctx cosmos.Context) LiquidityProviders {
	var lps LiquidityProviders
	iterator := k.GetLiquidityProviderIterator(ctx, common.BNBAsset)
	defer iterator.Close()
	for ; iterator.Valid(); iterator.Next() {
		var lp LiquidityProvider
		k.Cdc().MustUnmarshal(iterator.Value(), &lp)
		lps = append(lps, lp)
	}
	return lps
}

func (HandlerDonateSuite) TestDonate(c *C) {
	w := getHandlerTestWrapper(c, 1, true, true)
	// happy path
	prePool, err := w.keeper.GetPool(w.ctx, common.BNBAsset)
	c.Assert(err, IsNil)
	mgr := NewDummyMgrWithKeeper(w.keeper)
	donateHandler := NewDonateHandler(mgr)
	msg := NewMsgDonate(GetRandomTx(), common.BNBAsset, cosmos.NewUint(common.One*5), cosmos.NewUint(common.One*5), w.activeNodeAccount.NodeAddress)
	_, err = donateHandler.Run(w.ctx, msg)
	c.Assert(err, IsNil)
	afterPool, err := w.keeper.GetPool(w.ctx, common.BNBAsset)
	c.Assert(err, IsNil)
	c.Assert(afterPool.BalanceRune.String(), Equals, prePool.BalanceRune.Add(msg.RuneAmount).String())
	c.Assert(afterPool.BalanceAsset.String(), Equals, prePool.BalanceAsset.Add(msg.AssetAmount).String())

	msgBan := NewMsgBan(GetRandomBech32Addr(), w.activeNodeAccount.NodeAddress)
	result, err := donateHandler.Run(w.ctx, msgBan)
	c.Check(err, NotNil)
	c.Check(errors.Is(err, errInvalidMessage), Equals, true)
	c.Check(result, IsNil)

	testKeeper := NewHandlerDonateTestHelper(w.keeper)
	testKeeper.failToGetPool = true
	donateHandler1 := NewDonateHandler(NewDummyMgrWithKeeper(testKeeper))
	result, err = donateHandler1.Run(w.ctx, msg)
	c.Check(err, NotNil)
	c.Check(errors.Is(err, errInternal), Equals, true)
	c.Check(result, IsNil)

	testKeeper = NewHandlerDonateTestHelper(w.keeper)
	testKeeper.failToSavePool = true
	donateHandler2 := NewDonateHandler(NewDummyMgrWithKeeper(testKeeper))
	result, err = donateHandler2.Run(w.ctx, msg)
	c.Check(err, NotNil)
	c.Check(errors.Is(err, errInternal), Equals, true)
	c.Check(result, IsNil)
}

func (HandlerDonateSuite) TestHandleMsgDonateValidation(c *C) {
	w := getHandlerTestWrapper(c, 1, true, false)
	testCases := []struct {
		name        string
		msg         *MsgDonate
		expectedErr error
	}{
		{
			name:        "invalid signer address should fail",
			msg:         NewMsgDonate(GetRandomTx(), common.BNBAsset, cosmos.NewUint(common.One*5), cosmos.NewUint(common.One*5), cosmos.AccAddress{}),
			expectedErr: se.ErrInvalidAddress,
		},
		{
			name:        "empty asset should fail",
			msg:         NewMsgDonate(GetRandomTx(), common.Asset{}, cosmos.NewUint(common.One*5), cosmos.NewUint(common.One*5), w.activeNodeAccount.NodeAddress),
			expectedErr: se.ErrUnknownRequest,
		},
		{
			name:        "pool doesn't exist should fail",
			msg:         NewMsgDonate(GetRandomTx(), common.BNBAsset, cosmos.NewUint(common.One*5), cosmos.NewUint(common.One*5), w.activeNodeAccount.NodeAddress),
			expectedErr: se.ErrUnknownRequest,
		},
		{
			name:        "synth asset should fail",
			msg:         NewMsgDonate(GetRandomTx(), common.BNBAsset.GetSyntheticAsset(), cosmos.NewUint(common.One*5), cosmos.NewUint(common.One*5), w.activeNodeAccount.NodeAddress),
			expectedErr: errInvalidMessage,
		},
	}

	donateHandler := NewDonateHandler(NewDummyMgrWithKeeper(w.keeper))
	for _, item := range testCases {
		_, err := donateHandler.Run(w.ctx, item.msg)
		c.Check(errors.Is(err, item.expectedErr), Equals, true, Commentf("name:%s", item.name))
	}
}

func (HandlerDonateSuite) TestDonateLiquidityAuction(c *C) {
	w := getHandlerTestWrapper(c, 10, false, false)
	testKeeper := NewHandlerDonateTestHelper(w.keeper)
	testKeeper.mimir[constants.LiquidityAuction.String()] = 10 // current height

	// Set pool
	p, err := testKeeper.GetPool(w.ctx, common.BNBAsset)
	c.Assert(err, IsNil)
	p.Asset = common.BNBAsset
	p.Status = PoolAvailable
	p.BalanceRune = cosmos.ZeroUint()
	p.BalanceAsset = cosmos.ZeroUint()
	p.LPUnits = cosmos.ZeroUint()
	p.PendingInboundAsset = cosmos.NewUint(100 * common.One)
	c.Assert(testKeeper.SetPool(w.ctx, p), IsNil)

	// Set LP's
	for i := 1; i <= 4; i++ {
		na := GetRandomValidatorNode(NodeActive)
		c.Assert(testKeeper.SetNodeAccount(w.ctx, na), IsNil)

		btcProvider := NewBondProvider(GetRandomBech32Addr())
		btcProvider.Bonded = true
		bnbProvider := NewBondProvider(GetRandomBech32Addr())
		bp := NewBondProviders(na.NodeAddress)
		bp.Providers = []BondProvider{
			btcProvider,
			bnbProvider,
		}
		c.Assert(testKeeper.SetBondProviders(w.ctx, bp), IsNil)

		asset := cosmos.NewUint(uint64(i) * 10 * common.One)
		bnbLP := LiquidityProvider{
			Asset:        common.BNBAsset,
			RuneAddress:  GetRandomBaseAddress(),
			AssetAddress: GetRandomBNBAddress(),
			PendingAsset: asset,
			PendingRune:  cosmos.ZeroUint(),
			Units:        cosmos.ZeroUint(),
		}
		testKeeper.lps[bnbLP.RuneAddress] = asset.Uint64()
		testKeeper.SetLiquidityProvider(w.ctx, bnbLP)
	}

	lps := getLPs(c, testKeeper, w.ctx)

	// At the beginning we should have PendingRune, RuneDepositValue, AssetDepositValue and Units equal to zero.
	for _, lp := range lps {
		c.Assert(lp.PendingRune.IsZero(), Equals, true)
		c.Assert(lp.PendingAsset.Uint64(), Equals, testKeeper.lps[lp.RuneAddress], Commentf("expected %d got %d", testKeeper.lps[lp.RuneAddress], lp.PendingAsset.Uint64()))
		c.Assert(lp.RuneDepositValue.IsZero(), Equals, true)
		c.Assert(lp.AssetDepositValue.IsZero(), Equals, true)
		c.Assert(lp.Units.IsZero(), Equals, true)
	}

	mgr := NewDummyMgrWithKeeper(testKeeper)
	donateHandler := NewDonateHandler(mgr)
	msg := NewMsgDonate(GetRandomTx(), common.BNBAsset, cosmos.NewUint(100*common.One), cosmos.ZeroUint(), w.activeNodeAccount.NodeAddress)

	c.Assert(testKeeper.SetPool(w.ctx, p), IsNil)
	_, err = donateHandler.Run(w.ctx, msg)
	c.Assert(err, IsNil)

	lps = getLPs(c, testKeeper, w.ctx)

	// After we donate we should have something on RuneDepositValue, AssetDepositValue and Units. PendingRune and PendingAsset should now be zero.
	for _, lp := range lps {
		c.Assert(lp.PendingRune.IsZero(), Equals, true)
		c.Assert(lp.PendingAsset.IsZero(), Equals, true)
		c.Assert(lp.RuneDepositValue.Uint64(), Equals, testKeeper.lps[lp.RuneAddress])
		c.Assert(lp.AssetDepositValue.Uint64(), Equals, testKeeper.lps[lp.RuneAddress])
		c.Assert(lp.Units.Uint64(), Equals, testKeeper.lps[lp.RuneAddress])
	}

	// Check that the pool is updated with the 10*common.One pending asset from lp
	p, err = testKeeper.GetPool(w.ctx, common.BNBAsset)
	c.Assert(err, IsNil)
	c.Assert(p.LPUnits.Uint64(), Equals, uint64(100*common.One), Commentf("expected %d got %d", uint64(100*common.One), p.LPUnits.Uint64()))
	c.Assert(p.BalanceRune.Uint64(), Equals, uint64(100*common.One))
	c.Assert(p.BalanceAsset.Uint64(), Equals, uint64(100*common.One))
}

func (HandlerDonateSuite) TestDonateLiquidityAuctionBonded(c *C) {
	w := getHandlerTestWrapper(c, 10, false, false)
	testKeeper := NewHandlerDonateTestHelper(w.keeper)
	testKeeper.mimir[constants.LiquidityAuction.String()] = 19

	// Set pool
	p, err := testKeeper.GetPool(w.ctx, common.BNBAsset)
	c.Assert(err, IsNil)
	p.Asset = common.BNBAsset
	p.BalanceRune = cosmos.NewUint(common.One)
	p.BalanceAsset = cosmos.NewUint(common.One)
	p.LPUnits = cosmos.NewUint(common.One)
	p.PendingInboundAsset = cosmos.NewUint(40 * common.One)
	p.Status = PoolAvailable
	c.Assert(testKeeper.SetPool(w.ctx, p), IsNil)

	// Set LP's
	for i := 0; i < 4; i++ {
		na := GetRandomValidatorNode(NodeActive)
		c.Assert(testKeeper.SetNodeAccount(w.ctx, na), IsNil)

		btcProvider := NewBondProvider(GetRandomBech32Addr())
		btcProvider.Bonded = true
		bnbProvider := NewBondProvider(GetRandomBech32Addr())
		bp := NewBondProviders(na.NodeAddress)
		bp.Providers = []BondProvider{
			btcProvider,
			bnbProvider,
		}
		c.Assert(testKeeper.SetBondProviders(w.ctx, bp), IsNil)

		btcLP := LiquidityProvider{
			Asset:           common.BTCAsset,
			NodeBondAddress: na.NodeAddress,
			RuneAddress:     common.Address(btcProvider.BondAddress.String()),
			AssetAddress:    GetRandomBTCAddress(),
			PendingAsset:    cosmos.NewUint(10 * common.One),
			PendingRune:     cosmos.ZeroUint(),
			Units:           cosmos.ZeroUint(),
		}
		testKeeper.SetLiquidityProvider(w.ctx, btcLP)
	}

	lps := getLPs(c, testKeeper, w.ctx)

	// At the beginning we should have PendingRune, RuneDepositValue, AssetDepositValue and Units equal to zero.
	for _, lp := range lps {
		c.Assert(lp.PendingRune.IsZero(), Equals, true)
		c.Assert(lp.PendingAsset.Equal(cosmos.NewUint(10*common.One)), Equals, true)
		c.Assert(lp.RuneDepositValue.IsZero(), Equals, true)
		c.Assert(lp.AssetDepositValue.IsZero(), Equals, true)
		c.Assert(lp.Units.IsZero(), Equals, true)
	}

	mgr := NewDummyMgrWithKeeper(testKeeper)
	donateHandler := NewDonateHandler(mgr)
	msg := NewMsgDonate(GetRandomTx(), common.BNBAsset, cosmos.NewUint(10*common.One), cosmos.ZeroUint(), w.activeNodeAccount.NodeAddress)
	_, err = donateHandler.Run(w.ctx, msg)
	c.Assert(err, IsNil)

	lps = getLPs(c, testKeeper, w.ctx)

	// After we donate we should have the same values as before due the LP's aleady been bonded.
	for _, lp := range lps {
		c.Assert(lp.PendingRune.IsZero(), Equals, true)
		c.Assert(lp.PendingAsset.Equal(cosmos.NewUint(10*common.One)), Equals, true)
		c.Assert(lp.RuneDepositValue.IsZero(), Equals, true)
		c.Assert(lp.AssetDepositValue.IsZero(), Equals, true)
		c.Assert(lp.Units.IsZero(), Equals, true)
	}
}
