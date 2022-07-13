package thorchain

import (
	"errors"
	"fmt"
	"strings"

	se "github.com/cosmos/cosmos-sdk/types/errors"
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/x/thorchain/keeper"
)

type HandlerBondSuite struct{}

type TestBondKeeper struct {
	keeper.Keeper
	standbyNodeAccount  NodeAccount
	failGetNodeAccount  NodeAccount
	notEmptyNodeAccount NodeAccount
}

func (k *TestBondKeeper) GetNodeAccount(_ cosmos.Context, addr cosmos.AccAddress) (NodeAccount, error) {
	if k.standbyNodeAccount.NodeAddress.Equals(addr) {
		return k.standbyNodeAccount, nil
	}
	if k.failGetNodeAccount.NodeAddress.Equals(addr) {
		return NodeAccount{}, fmt.Errorf("you asked for this error")
	}
	if k.notEmptyNodeAccount.NodeAddress.Equals(addr) {
		return k.notEmptyNodeAccount, nil
	}
	return NodeAccount{}, nil
}

var _ = Suite(&HandlerBondSuite{})

func (HandlerBondSuite) TestBondHandler_ValidateActive(c *C) {
	ctx, k := setupKeeperForTest(c)

	activeNodeAccount := GetRandomValidatorNode(NodeActive)
	c.Assert(k.SetNodeAccount(ctx, activeNodeAccount), IsNil)

	vault := GetRandomVault()
	vault.Status = RetiringVault
	c.Assert(k.SetVault(ctx, vault), IsNil)

	handler := NewBondHandler(NewDummyMgrWithKeeper(k))

	txIn := common.NewTx(
		GetRandomTxHash(),
		GetRandomBNBAddress(),
		GetRandomBNBAddress(),
		common.Coins{
			common.NewCoin(common.RuneAsset(), cosmos.NewUint(10*common.One)),
		},
		// FIXME Use btc
		BNBGasFeeSingleton,
		"bond",
	)
	lp, _ := setupLiquidityBond(c, ctx, k, activeNodeAccount.BondAddress, cosmos.NewUint(100*common.One))
	msg := NewMsgBond(txIn, activeNodeAccount.NodeAddress, txIn.Coins[0].Amount, lp.RuneAddress, nil, activeNodeAccount.NodeAddress, -1)

	// happy path
	c.Assert(handler.validate(ctx, *msg), IsNil)

	vault.Status = ActiveVault
	c.Assert(k.SetVault(ctx, vault), IsNil)

	// unhappy path
	c.Assert(handler.validate(ctx, *msg), NotNil)
}

func (HandlerBondSuite) TestBondHandler_Run(c *C) {
	ctx, k1 := setupKeeperForTest(c)

	standbyNodeAccount := GetRandomValidatorNode(NodeStandby)
	k := &TestBondKeeper{
		Keeper:              k1,
		standbyNodeAccount:  standbyNodeAccount,
		failGetNodeAccount:  GetRandomValidatorNode(NodeStandby),
		notEmptyNodeAccount: GetRandomValidatorNode(NodeStandby),
	}
	// happy path
	c.Assert(k1.SetNodeAccount(ctx, standbyNodeAccount), IsNil)
	handler := NewBondHandler(NewDummyMgrWithKeeper(k1))
	txIn := common.NewTx(
		GetRandomTxHash(),
		GetRandomTHORAddress(),
		GetRandomTHORAddress(),
		common.Coins{
			common.NewCoin(common.RuneAsset(), cosmos.NewUint(10*common.One)),
		},
		common.Gas{
			common.NewCoin(common.RuneNative, cosmos.NewUint(200000)),
		},
		"bond",
	)
	amt := cosmos.NewUint(100 * common.One)

	lp, _ := setupLiquidityBond(c, ctx, k1, GetRandomTHORAddress(), amt)
	msg := NewMsgBond(txIn, GetRandomValidatorNode(NodeUnknown).NodeAddress, cosmos.NewUint(common.One), lp.RuneAddress, nil, standbyNodeAccount.NodeAddress, -1)
	_, err := handler.Run(ctx, msg)
	c.Assert(err, IsNil)
	coin := common.NewCoin(common.RuneNative, cosmos.NewUint(common.One))
	nativeRuneCoin, err := coin.Native()
	c.Assert(err, IsNil)
	c.Assert(k1.HasCoins(ctx, msg.NodeAddress, cosmos.NewCoins(nativeRuneCoin)), Equals, true)
	na, err := k1.GetNodeAccount(ctx, msg.NodeAddress)
	c.Assert(err, IsNil)
	c.Assert(na.Status.String(), Equals, NodeWhiteListed.String())
	c.Assert(na.Bond.Uint64(), Equals, amt.Uint64(), Commentf("%d\n", na.Bond.Uint64()))

	// simulate fail to get node account
	handler = NewBondHandler(NewDummyMgrWithKeeper(k))
	msg = NewMsgBond(txIn, k.failGetNodeAccount.NodeAddress, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, standbyNodeAccount.NodeAddress, -1)
	_, err = handler.Run(ctx, msg)
	c.Assert(errors.Is(err, errInternal), Equals, true)

	// When node account is standby , it is ok to bond
	lp, _ = setupLiquidityBond(c, ctx, k, common.Address(k.notEmptyNodeAccount.NodeAddress.String()), amt)
	msg = NewMsgBond(txIn, k.notEmptyNodeAccount.NodeAddress, cosmos.NewUint(common.One), lp.RuneAddress, nil, standbyNodeAccount.NodeAddress, -1)
	_, err = handler.Run(ctx, msg)
	c.Assert(err, IsNil)
}

func (HandlerBondSuite) TestBondHandlerFailValidation(c *C) {
	ctx, k := setupKeeperForTest(c)
	standbyNodeAccount := GetRandomValidatorNode(NodeStandby)
	c.Assert(k.SetNodeAccount(ctx, standbyNodeAccount), IsNil)
	handler := NewBondHandler(NewDummyMgrWithKeeper(k))
	txIn := common.NewTx(
		GetRandomTxHash(),
		GetRandomTHORAddress(),
		GetRandomTHORAddress(),
		common.Coins{
			common.NewCoin(common.RuneAsset(), cosmos.NewUint(10*common.One)),
		},
		BNBGasFeeSingleton,
		"apply",
	)
	txInNoTxID := txIn
	txInNoTxID.ID = ""
	testCases := []struct {
		name        string
		msg         *MsgBond
		expectedErr error
	}{
		{
			name:        "empty node address",
			msg:         NewMsgBond(txIn, cosmos.AccAddress{}, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, standbyNodeAccount.NodeAddress, -1),
			expectedErr: se.ErrInvalidAddress,
		},
		{
			name:        "zero bond",
			msg:         NewMsgBond(txIn, GetRandomValidatorNode(NodeStandby).NodeAddress, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, standbyNodeAccount.NodeAddress, -1),
			expectedErr: se.ErrUnknownRequest,
		},
		{
			name:        "empty bond address",
			msg:         NewMsgBond(txIn, GetRandomValidatorNode(NodeStandby).NodeAddress, cosmos.NewUint(common.One), common.Address(""), nil, standbyNodeAccount.NodeAddress, -1),
			expectedErr: se.ErrInvalidAddress,
		},
		{
			name:        "empty request hash",
			msg:         NewMsgBond(txInNoTxID, GetRandomValidatorNode(NodeStandby).NodeAddress, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, standbyNodeAccount.NodeAddress, -1),
			expectedErr: se.ErrUnknownRequest,
		},
		{
			name:        "empty signer",
			msg:         NewMsgBond(txIn, GetRandomValidatorNode(NodeStandby).NodeAddress, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, cosmos.AccAddress{}, -1),
			expectedErr: se.ErrInvalidAddress,
		},
		{
			name:        "active node",
			msg:         NewMsgBond(txIn, GetRandomValidatorNode(NodeActive).NodeAddress, cosmos.NewUint(common.One), GetRandomBNBAddress(), nil, cosmos.AccAddress{}, -1),
			expectedErr: se.ErrInvalidAddress,
		},
	}
	for _, item := range testCases {
		c.Log(item.name)
		_, err := handler.Run(ctx, item.msg)
		c.Check(errors.Is(err, item.expectedErr), Equals, true, Commentf("name: %s, %s != %s", item.name, item.expectedErr, err))
	}
}

func (HandlerBondSuite) TestBondProvider_Validate(c *C) {
	ctx, k := setupKeeperForTest(c)
	activeNodeAccount := GetRandomValidatorNode(NodeActive)
	c.Assert(k.SetNodeAccount(ctx, activeNodeAccount), IsNil)
	standbyNodeAccount := GetRandomValidatorNode(NodeStandby)
	c.Assert(k.SetNodeAccount(ctx, standbyNodeAccount), IsNil)
	handler := NewBondHandler(NewDummyMgrWithKeeper(k))
	txIn := GetRandomTx()
	amt := cosmos.NewUint(100 * common.One)
	txIn.Coins = common.NewCoins(common.NewCoin(common.RuneAsset(), amt))
	activeNA := activeNodeAccount.NodeAddress
	activeNAAddress := common.Address(activeNA.String())
	standbyNA := standbyNodeAccount.NodeAddress
	standbyNAAddress := common.Address(standbyNA.String())
	additionalBondAddress := GetRandomBech32Addr()

	errCheck := func(c *C, err error, str string) {
		c.Check(strings.Contains(err.Error(), str), Equals, true, Commentf("%s != %w", str, err))
	}

	// TEST VALIDATION //

	// bond without liquidity
	msg := NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), standbyNAAddress, additionalBondAddress, activeNA, -1)
	err := handler.validate(ctx, *msg)
	errCheck(c, err, "insufficient liquidity in whitelisted pools")

	// happy path
	standbyNAAddressLP, _ := setupLiquidityBond(c, ctx, k, standbyNAAddress, amt)
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), standbyNAAddressLP.RuneAddress, additionalBondAddress, activeNA, -1)
	err = handler.validate(ctx, *msg)
	c.Assert(err, IsNil)

	// try to bond while node account is active
	lp, _ := setupLiquidityBond(c, ctx, k, activeNAAddress, amt)
	msg = NewMsgBond(txIn, activeNA, cosmos.NewUint(common.One), lp.RuneAddress, nil, activeNA, -1)
	err = handler.validate(ctx, *msg)
	errCheck(c, err, "cannot add bond while the network is not churning")

	// try to bond with a bnb address
	lp, _ = setupLiquidityBond(c, ctx, k, GetRandomTHORAddress(), amt)
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), lp.AssetAddress, nil, activeNA, -1)
	err = handler.validate(ctx, *msg)
	errCheck(c, err, "bonding address is NOT a THORChain address")

	// try to bond with a valid additional bond provider
	bp := NewBondProviders(standbyNA)
	bp.Providers = []BondProvider{NewBondProvider(additionalBondAddress)}
	c.Assert(k.SetBondProviders(ctx, bp), IsNil)
	lp, _ = setupLiquidityBond(c, ctx, k, common.Address(additionalBondAddress.String()), amt)
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), lp.RuneAddress, nil, activeNA, -1)
	err = handler.validate(ctx, *msg)
	c.Assert(err, IsNil)

	// try to bond with an invalid additional bond provider
	lp, _ = setupLiquidityBond(c, ctx, k, GetRandomTHORAddress(), amt)
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), lp.RuneAddress, nil, activeNA, -1)
	err = handler.validate(ctx, *msg)
	errCheck(c, err, "bond address is not valid for node account")
}

func (HandlerBondSuite) TestBondProvider_OperatorFee(c *C) {
	ctx, k := setupKeeperForTest(c)
	handler := NewBondHandler(NewDummyMgrWithKeeper(k))

	standbyNodeAccount := GetRandomValidatorNode(NodeStandby)
	operatorBondAddress := GetRandomRUNEAddress()
	operatorAccAddress, _ := operatorBondAddress.AccAddress()
	providerBondAddress := GetRandomRUNEAddress()
	providerAccAddr, _ := providerBondAddress.AccAddress()
	standbyNodeAccount.BondAddress = operatorBondAddress

	c.Assert(k.SetNodeAccount(ctx, standbyNodeAccount), IsNil)

	standbyNodeAddr := standbyNodeAccount.NodeAddress
	amt := cosmos.NewUint(100 * common.One)
	txIn := GetRandomTx()
	txIn.Coins = common.NewCoins(common.NewCoin(common.RuneAsset(), amt))

	/* Test Validation and Handling */

	// happy path should be able to set node operator fee
	lp, _ := setupLiquidityBond(c, ctx, k, operatorBondAddress, amt)
	msg := NewMsgBond(txIn, standbyNodeAddr, cosmos.NewUint(common.One), lp.RuneAddress, providerAccAddr, operatorAccAddress, 5000)
	err := handler.validate(ctx, *msg)
	c.Assert(err, IsNil)

	// Can't add more bond for same provider through msg_bond
	// msg = NewMsgBond(txIn, standbyNodeAddr, operatorBondAddress, nil, operatorAccAddress, 6000)
	// err = handler.validate(ctx, *msg)
	// c.Assert(err.Error(), Equals, fmt.Sprintf("cannot add more bond through msg_bond, use add_liquidity: %s", operatorBondAddress))

	err = handler.handle(ctx, *msg)
	c.Assert(err, IsNil)
	bp, _ := k.GetBondProviders(ctx, standbyNodeAccount.NodeAddress)
	c.Assert(bp.NodeOperatorFee.Uint64(), Equals, uint64(5000))

	// Check that a bond provider for the operator + new provider was added
	c.Assert(len(bp.Providers), Equals, 2)

	// try to increase operator fee after provider has bonded, should fail
	bp.Providers[1].Bond = cosmos.NewUint(100)
	bp.NodeOperatorFee = cosmos.NewUint(5000)
	c.Assert(k.SetBondProviders(ctx, bp), IsNil)
	msg = NewMsgBond(txIn, standbyNodeAddr, cosmos.NewUint(common.One), operatorBondAddress, providerAccAddr, operatorAccAddress, 6000)
	err = handler.validate(ctx, *msg)
	c.Assert(err.Error(), Equals, "can't increase operator fee after a provider has bonded: unknown request")

	// Should be able to decrease operator fee after provider has bonded
	msg = NewMsgBond(txIn, standbyNodeAddr, cosmos.NewUint(common.One), operatorBondAddress, providerAccAddr, operatorAccAddress, 4000)
	err = handler.validate(ctx, *msg)
	c.Assert(err, IsNil)

	err = handler.handle(ctx, *msg)
	c.Assert(err, IsNil)
	bp, _ = k.GetBondProviders(ctx, standbyNodeAccount.NodeAddress)
	c.Assert(bp.NodeOperatorFee.Uint64(), Equals, uint64(4000))

	msg = NewMsgBond(txIn, standbyNodeAddr, cosmos.NewUint(common.One), providerBondAddress, providerAccAddr, providerAccAddr, 4000)
	err = handler.validate(ctx, *msg)
	c.Assert(err.Error(), Equals, "only node operator can set fee: unknown request")

	// If nodeAcc.BondAddress is empty, any address should be able to set operator fee (and become bonder address)
	standbyNodeAccount.BondAddress = common.NoAddress
	c.Assert(k.SetNodeAccount(ctx, standbyNodeAccount), IsNil)
	bp.Providers = []BondProvider{}
	c.Assert(k.SetBondProviders(ctx, bp), IsNil)
	lp, _ = setupLiquidityBond(c, ctx, k, providerBondAddress, amt)
	msg = NewMsgBond(txIn, standbyNodeAddr, cosmos.NewUint(common.One), lp.RuneAddress, providerAccAddr, providerAccAddr, 4000)
	err = handler.validate(ctx, *msg)
	c.Assert(err, IsNil)
}

func (HandlerBondSuite) TestBondProvider_Handler(c *C) {
	ctx, k := setupKeeperForTest(c)
	activeNodeAccount := GetRandomValidatorNode(NodeActive)
	c.Assert(k.SetNodeAccount(ctx, activeNodeAccount), IsNil)
	standbyNodeAccount := GetRandomValidatorNode(NodeStandby)
	c.Assert(k.SetNodeAccount(ctx, standbyNodeAccount), IsNil)
	handler := NewBondHandler(NewDummyMgrWithKeeper(k))
	txIn := GetRandomTx()
	amt := cosmos.NewUint(100 * common.One)
	txIn.Coins = common.NewCoins(common.NewCoin(common.RuneAsset(), amt))
	activeNA := activeNodeAccount.NodeAddress
	standbyNA := standbyNodeAccount.NodeAddress
	standbyNAAddress := common.Address(standbyNA.String())
	additionalBondAddress := GetRandomBech32Addr()
	FundAccount(c, ctx, k, standbyNA, amt.Uint64())
	FundAccount(c, ctx, k, activeNA, amt.Uint64())

	// TEST HANDLER //

	// happy path, and add a whitelisted address
	standbyNALP, _ := setupLiquidityBond(c, ctx, handler.mgr.Keeper(), standbyNAAddress, amt)
	msg := NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), standbyNALP.RuneAddress, additionalBondAddress, activeNA, -1)
	err := handler.handle(ctx, *msg)
	c.Assert(err, IsNil)
	na, _ := handler.mgr.Keeper().GetNodeAccount(ctx, standbyNA)
	// GetRandomValidatorNode returns a node with 100 bond
	c.Check(na.Bond.Uint64(), Equals, amt.MulUint64(2).Uint64(), Commentf("%d", na.Bond.Uint64()))
	bp, _ := k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Providers, HasLen, 2)
	c.Assert(bp.Has(additionalBondAddress), Equals, true)
	// New BP should have no bond
	c.Assert(bp.Get(additionalBondAddress).Bond.Uint64(), Equals, uint64(0), Commentf("%d", bp.Get(additionalBondAddress).Bond.Uint64()))
	// First BP should have its added bond, and it should have the orignal 100 bond that the node was created with - bond is re-distributed
	// to current BPs before new bond is added
	c.Assert(bp.Get(standbyNA).Bond.Uint64(), Equals, cosmos.NewUint(100*common.One).Uint64(), Commentf("%d", bp.Get(standbyNA).Bond.Uint64()))

	// bond with additional bonder
	additionalLP, _ := setupLiquidityBond(c, ctx, handler.mgr.Keeper(), common.Address(additionalBondAddress.String()), amt)
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), additionalLP.RuneAddress, nil, standbyNA, -1)
	err = handler.handle(ctx, *msg)
	c.Assert(err, IsNil)
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Providers, HasLen, 2)
	c.Assert(bp.Has(additionalBondAddress), Equals, true)
	c.Assert(bp.Get(additionalBondAddress).Bond.Uint64(), Equals, uint64(100*common.One), Commentf("%d", bp.Get(additionalBondAddress).Bond.Uint64()))

	// bond with random bonder (doesnt' add new provider, still 2) - effectively adding to rewards, since this random address is not a BP
	msg = NewMsgBond(txIn, standbyNA, cosmos.NewUint(common.One), GetRandomTHORAddress(), nil, activeNA, -1)
	err = handler.handle(ctx, *msg)
	c.Assert(err, IsNil)
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Providers, HasLen, 2)

	// Set the node operator fee to 5%
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	bp.NodeOperatorFee = cosmos.NewUint(500)
	c.Assert(k.SetBondProviders(ctx, bp), IsNil)

	// Simulate Network Rewards by adding to the bond
	na, _ = handler.mgr.Keeper().GetNodeAccount(ctx, standbyNA)
	na.Bond = na.Bond.Add(cosmos.NewUint(200 * common.One))
	c.Assert(k.SetNodeAccount(ctx, na), IsNil)

	// Check total bond - 400 RUNE
	na, _ = handler.mgr.Keeper().GetNodeAccount(ctx, standbyNA)
	c.Check(na.Bond.Uint64(), Equals, amt.MulUint64(5).Uint64(), Commentf("%d", na.Bond.Uint64()))

	// Check BP bond - Node Operator should have 200 (2/3rd share), BP #2 should have 100 (1/3rd share)
	// This means there are 300 RUNE in rewards to distribute (NodeAccount.Bond - sum(BondProviders bond))
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Get(additionalBondAddress).Bond.Uint64(), Equals, amt.Uint64(), Commentf("%d", bp.Get(additionalBondAddress).Bond.Uint64()))
	c.Assert(bp.Get(standbyNA).Bond.Uint64(), Equals, amt.MulUint64(2).Uint64(), Commentf("%d", bp.Get(standbyNA).Bond.Uint64()))

	// BP #2 Adds more bond through liquidity after rewards were earned - rewards should be distributed first
	txIn = common.NewTx(
		GetRandomTxHash(),
		GetRandomBTCAddress(),
		GetRandomBTCAddress(),
		common.Coins{
			common.NewCoin(common.RuneAsset(), cosmos.NewUint(10*common.One)),
			common.NewCoin(common.BTCAsset, cosmos.NewUint(10*common.One)),
		},
		BNBGasFeeSingleton,
		"bond",
	)
	addHandler := NewAddLiquidityHandler(NewDummyMgrWithKeeper(k))
	addMsg := NewMsgAddLiquidity(txIn, common.BTCAsset, amt, amt, additionalLP.RuneAddress, additionalLP.AssetAddress, "", cosmos.ZeroUint(), additionalBondAddress)
	// msg = NewMsgBond(txIn, standbyNA, common.Address(additionalBondAddress.String()), nil, additionalBondAddress, -1)
	err = addHandler.handle(ctx, *addMsg)
	c.Assert(err, IsNil)
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Get(additionalBondAddress).Bond.Uint64(), Equals, uint64(26333333333), Commentf("%d", bp.Get(additionalBondAddress).Bond.Uint64()))

	// Check BP Bond - Node Operator Should have 2/3rd rewards + 5% operator fee of BP#2 rewards (405)
	// BP#2 should have 1/3rd rewards - 5% operator fee + the 100 RUNE new bond (295)
	bp, _ = k.GetBondProviders(ctx, standbyNA)
	c.Assert(bp.Providers, HasLen, 2)
	c.Assert(bp.Get(additionalBondAddress).Bond.Uint64(), Equals, uint64(26333333333), Commentf("%d", bp.Get(additionalBondAddress).Bond.Uint64()))
	c.Assert(bp.Get(standbyNA).Bond.Uint64(), Equals, uint64(33666666667), Commentf("%d", bp.Get(standbyNA).Bond.Uint64()))
}

func setupLiquidityBond(c *C, ctx cosmos.Context, k keeper.Keeper, addr common.Address, bond cosmos.Uint) (LiquidityProvider, cosmos.Uint) {
	// Coins sent to BondName are sent to NodeAccount
	FundModule(c, ctx, k, BondName, 10*common.One)
	lp := LiquidityProvider{
		Asset:             common.BTCAsset,
		RuneAddress:       common.Address(addr),
		AssetAddress:      GetRandomBTCAddress(),
		Units:             cosmos.NewUint(10000000000000),
		PendingRune:       cosmos.ZeroUint(),
		PendingAsset:      cosmos.ZeroUint(),
		RuneDepositValue:  bond,
		AssetDepositValue: cosmos.NewUint(10000000000),
	}
	k.SetLiquidityProvider(ctx, lp)
	pool, err := k.GetPool(ctx, common.BTCAsset)
	c.Assert(err, IsNil)
	if pool.IsEmpty() {
		pool = Pool{
			BalanceRune:  bond,
			BalanceAsset: cosmos.NewUint(10000000000),
			Asset:        common.BTCAsset,
			LPUnits:      cosmos.NewUint(10000000000000),
			Status:       PoolAvailable,
		}
	} else {
		pool.BalanceAsset.Add(bond)
	}
	c.Assert(k.SetPool(ctx, pool), IsNil)
	k.SetLiquidityProvider(ctx, lp)

	calcBond := common.GetSafeShare(lp.Units, pool.LPUnits, pool.BalanceRune)
	return lp, calcBond
}
