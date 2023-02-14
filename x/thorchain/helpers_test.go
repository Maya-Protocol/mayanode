package thorchain

import (
	"fmt"
	"strings"

	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/constants"
	"gitlab.com/mayachain/thornode/x/thorchain/keeper"
	"gitlab.com/mayachain/thornode/x/thorchain/types"
)

type HelperSuite struct{}

var _ = Suite(&HelperSuite{})

type TestRefundBondKeeper struct {
	keeper.KVStoreDummy
	ygg     Vault
	pool    Pool
	na      NodeAccount
	naBond  cosmos.Uint
	bp      BondProviders
	lp      LiquidityProvider
	vaults  Vaults
	modules map[string]int64
}

type TestHelpersKeeper struct {
	keeper.KVStoreDummy
	nas types.NodeAccounts
}

func (k *TestRefundBondKeeper) GetAsgardVaultsByStatus(_ cosmos.Context, _ VaultStatus) (Vaults, error) {
	return k.vaults, nil
}

func (k *TestRefundBondKeeper) VaultExists(_ cosmos.Context, pk common.PubKey) bool {
	return true
}

func (k *TestRefundBondKeeper) GetVault(_ cosmos.Context, pk common.PubKey) (Vault, error) {
	if k.ygg.PubKey.Equals(pk) {
		return k.ygg, nil
	}
	return Vault{}, errKaboom
}

func (k *TestRefundBondKeeper) GetLeastSecure(ctx cosmos.Context, vaults Vaults, signingTransPeriod int64) Vault {
	return vaults[0]
}

func (k *TestRefundBondKeeper) GetPool(_ cosmos.Context, asset common.Asset) (Pool, error) {
	if k.pool.Asset.Equals(asset) {
		return k.pool, nil
	}
	return NewPool(), errKaboom
}

func (k *TestRefundBondKeeper) SetNodeAccount(_ cosmos.Context, na NodeAccount) error {
	k.na = na
	return nil
}

func (k *TestRefundBondKeeper) SetPool(_ cosmos.Context, p Pool) error {
	if k.pool.Asset.Equals(p.Asset) {
		k.pool = p
		return nil
	}
	return errKaboom
}

func (k *TestRefundBondKeeper) DeleteVault(_ cosmos.Context, key common.PubKey) error {
	if k.ygg.PubKey.Equals(key) {
		k.ygg = NewVault(1, InactiveVault, AsgardVault, GetRandomPubKey(), common.Chains{common.BNBChain}.Strings(), []ChainContract{})
	}
	return nil
}

func (k *TestRefundBondKeeper) SetVault(ctx cosmos.Context, vault Vault) error {
	if k.ygg.PubKey.Equals(vault.PubKey) {
		k.ygg = vault
	}
	return nil
}

func (k *TestRefundBondKeeper) SetBondProviders(ctx cosmos.Context, bp BondProviders) error {
	k.bp = bp
	return nil
}

func (k *TestRefundBondKeeper) GetBondProviders(ctx cosmos.Context, add cosmos.AccAddress) (BondProviders, error) {
	return k.bp, nil
}

func (k *TestRefundBondKeeper) SendFromModuleToModule(_ cosmos.Context, from, to string, coins common.Coins) error {
	k.modules[from] -= int64(coins[0].Amount.Uint64())
	k.modules[to] += int64(coins[0].Amount.Uint64())
	return nil
}

func (k *TestRefundBondKeeper) CalcNodeLiquidityBond(_ cosmos.Context, na NodeAccount) (cosmos.Uint, error) {
	return k.naBond, nil
}

func (k *TestHelpersKeeper) CalcNodeLiquidityBond(_ cosmos.Context, na NodeAccount) (cosmos.Uint, error) {
	for _, nodeAccount := range k.nas {
		if nodeAccount.BondAddress.Equals(na.BondAddress) {
			return nodeAccount.Bond, nil
		}
	}
	return cosmos.ZeroUint(), nil
}

func (k *TestRefundBondKeeper) SetLiquidityProvider(_ cosmos.Context, lp LiquidityProvider) {
	k.lp = lp
}

func (k *TestRefundBondKeeper) GetLiquidityProvider(_ cosmos.Context, asset common.Asset, addr common.Address) (LiquidityProvider, error) {
	return k.lp, nil
}

func (k *TestRefundBondKeeper) GetLiquidityProviderByAssets(_ cosmos.Context, assets common.Assets, addr common.Address) (LiquidityProviders, error) {
	return LiquidityProviders{k.lp}, nil
}

func (s *HelperSuite) TestPausedLP(c *C) {
	ctx, mgr := setupManagerForTest(c)

	c.Check(isLPPaused(ctx, common.BNBChain, mgr), Equals, false)
	c.Check(isLPPaused(ctx, common.BTCChain, mgr), Equals, false)

	mgr.Keeper().SetMimir(ctx, "PauseLPBTC", 1)
	c.Check(isLPPaused(ctx, common.BTCChain, mgr), Equals, true)

	mgr.Keeper().SetMimir(ctx, "PauseLP", 1)
	c.Check(isLPPaused(ctx, common.BNBChain, mgr), Equals, true)
}

func (s *HelperSuite) TestRefundBondError(c *C) {
	ctx, _ := setupKeeperForTest(c)
	// active node should not refund bond
	pk := GetRandomPubKey()
	na := GetRandomValidatorNode(NodeActive)
	na.PubKeySet.Secp256k1 = pk
	na.Reward = cosmos.NewUint(100 * common.One)
	tx := GetRandomTx()
	tx.FromAddress = GetRandomBaseAddress()
	keeper1 := &TestRefundBondKeeper{
		modules: make(map[string]int64),
		naBond:  cosmos.NewUint(100 * common.One),
	}
	mgr := NewDummyMgrWithKeeper(keeper1)
	c.Assert(refundBond(ctx, tx, na.NodeAddress, &na, mgr), IsNil)

	// fail to get vault should return an error
	na.UpdateStatus(NodeStandby, ctx.BlockHeight())
	keeper1.na = na
	mgr.K = keeper1
	c.Assert(refundBond(ctx, tx, na.NodeAddress, &na, mgr), NotNil)

	// if the vault is not a yggdrasil pool , it should return an error
	ygg := NewVault(ctx.BlockHeight(), ActiveVault, AsgardVault, pk, common.Chains{common.BNBChain}.Strings(), []ChainContract{})
	ygg.Coins = common.Coins{}
	keeper1.ygg = ygg
	mgr.K = keeper1
	c.Assert(refundBond(ctx, tx, na.NodeAddress, &na, mgr), NotNil)

	// fail to get pool should fail
	ygg = NewVault(ctx.BlockHeight(), ActiveVault, YggdrasilVault, pk, common.Chains{common.BNBChain}.Strings(), []ChainContract{})
	ygg.Coins = common.Coins{
		common.NewCoin(common.BaseAsset(), cosmos.NewUint(27*common.One)),
		common.NewCoin(common.BNBAsset, cosmos.NewUint(27*common.One)),
	}
	keeper1.ygg = ygg
	mgr.K = keeper1
	mgr.slasher = BlankSlasherManager{}
	c.Assert(refundBond(ctx, tx, na.NodeAddress, &na, mgr), NotNil)

	// when ygg asset in RUNE is more then bond , thorchain should slash the node account with all their bond
	keeper1.pool = Pool{
		Asset:        common.BNBAsset,
		BalanceRune:  cosmos.NewUint(1024 * common.One),
		BalanceAsset: cosmos.NewUint(167 * common.One),
	}
	mgr.K = keeper1
	c.Assert(refundBond(ctx, tx, na.NodeAddress, &na, mgr), IsNil)
	// make sure no tx has been generated for refund
	items, err := mgr.TxOutStore().GetOutboundItems(ctx)
	c.Assert(err, IsNil)
	c.Check(items, HasLen, 0)
}

func (s *HelperSuite) TestRefundBondHappyPath(c *C) {
	ctx, mgr := setupManagerForTest(c)
	na := GetRandomValidatorNode(NodeActive)
	na.Reward = cosmos.NewUint(12098 * common.One)
	naBond := cosmos.NewUint(23376 * common.One)
	acc, err := na.BondAddress.AccAddress()
	c.Assert(err, IsNil)
	bp := NewBondProviders(na.NodeAddress)
	bp.Providers = append(bp.Providers, NewBondProvider(acc))
	bp.Providers[0].Bonded = true
	pk := GetRandomPubKey()
	na.PubKeySet.Secp256k1 = pk
	ygg := NewVault(ctx.BlockHeight(), ActiveVault, YggdrasilVault, pk, common.Chains{common.BNBChain}.Strings(), []ChainContract{})

	ygg.Coins = common.Coins{
		common.NewCoin(common.BaseAsset(), cosmos.NewUint(3946*common.One)),
		common.NewCoin(common.BNBAsset, cosmos.NewUint(27*common.One)),
	}
	poolUnits := cosmos.NewUint(23789 * common.One)
	lpUnits := cosmos.NewUint(23376 * common.One)
	keeper := &TestRefundBondKeeper{
		pool: Pool{
			Asset:        common.BNBAsset,
			BalanceRune:  poolUnits,
			BalanceAsset: cosmos.NewUint(167 * common.One),
			LPUnits:      poolUnits,
			Status:       PoolAvailable,
		},
		ygg:     ygg,
		vaults:  Vaults{GetRandomVault()},
		modules: make(map[string]int64),
		naBond:  naBond,
		bp:      bp,
		lp: LiquidityProvider{
			Asset:        common.BNBAsset,
			Units:        lpUnits,
			RuneAddress:  common.Address(na.BondAddress.String()),
			AssetAddress: GetRandomBNBAddress(),
		},
	}
	mgr.K = keeper
	mgr.slasher, err = GetSlasher(mgr.currentVersion, keeper, mgr.eventMgr)
	c.Assert(err, IsNil)
	na.Status = NodeStandby
	tx := GetRandomTx()
	tx.FromAddress, _ = common.NewAddress(na.BondAddress.String())
	c.Assert(err, IsNil)
	err = refundBond(ctx, tx, na.NodeAddress, &na, mgr)
	c.Assert(err, IsNil)
	items, err := mgr.TxOutStore().GetOutboundItems(ctx)
	c.Assert(err, IsNil)
	c.Assert(items, HasLen, 0)
	// we have pool units equal rune balance we can avoid calculating slash to units
	expectedUnits := uint64(1168781135568)
	c.Assert(err, IsNil)
	c.Assert(keeper.lp.Units.Uint64(), Equals, expectedUnits, Commentf("expected %d, got %d", expectedUnits, keeper.lp.Units.Uint64()))
	c.Assert(keeper.pool.LPUnits.Equal(poolUnits), Equals, true, Commentf("expected %d, got %d", poolUnits.Uint64(), keeper.pool.LPUnits.Uint64()))
	c.Assert(keeper.na.Status == NodeStandby, Equals, true)
}

func (s *HelperSuite) TestRefundBondDisableRequestToLeaveNode(c *C) {
	ctx, mgr := setupManagerForTest(c)
	na := GetRandomValidatorNode(NodeActive)
	naBond := cosmos.NewUint(23376 * common.One)
	acc, err := na.BondAddress.AccAddress()
	c.Assert(err, IsNil)
	bp := NewBondProviders(na.NodeAddress)
	bp.Providers = append(bp.Providers, NewBondProvider(acc))
	bp.Providers[0].Bonded = true
	pk := GetRandomPubKey()
	na.PubKeySet.Secp256k1 = pk
	ygg := NewVault(ctx.BlockHeight(), ActiveVault, YggdrasilVault, pk, common.Chains{common.BNBChain}.Strings(), []ChainContract{})

	ygg.Coins = common.Coins{
		common.NewCoin(common.BaseAsset(), cosmos.NewUint(3946*common.One)),
		common.NewCoin(common.BNBAsset, cosmos.NewUint(27*common.One)),
	}
	poolUnits := cosmos.NewUint(23789 * common.One)
	lpUnits := cosmos.NewUint(23376 * common.One)
	keeper := &TestRefundBondKeeper{
		pool: Pool{
			Asset:        common.BNBAsset,
			BalanceRune:  poolUnits,
			BalanceAsset: cosmos.NewUint(167 * common.One),
			LPUnits:      poolUnits,
			Status:       PoolAvailable,
		},
		ygg:     ygg,
		vaults:  Vaults{GetRandomVault()},
		modules: make(map[string]int64),
		naBond:  naBond,
		bp:      bp,
		lp: LiquidityProvider{
			Asset:        common.BNBAsset,
			Units:        lpUnits,
			RuneAddress:  common.Address(na.BondAddress.String()),
			AssetAddress: GetRandomBNBAddress(),
		},
	}

	mgr.K = keeper
	mgr.slasher, err = GetSlasher(mgr.currentVersion, keeper, mgr.eventMgr)
	c.Assert(err, IsNil)
	na.Status = NodeStandby
	na.RequestedToLeave = true
	tx := GetRandomTx()
	tx.FromAddress, _ = common.NewAddress(na.BondAddress.String())
	c.Assert(err, IsNil)
	err = refundBond(ctx, tx, na.NodeAddress, &na, mgr)
	c.Assert(err, IsNil)
	items, err := mgr.TxOutStore().GetOutboundItems(ctx)
	c.Assert(err, IsNil)
	c.Assert(items, HasLen, 0)
	// we have pool units equal rune balance we can avoid calculating slash to units
	expectedUnits := uint64(1168781135568)
	c.Assert(err, IsNil)
	c.Assert(keeper.lp.Units.Uint64(), Equals, expectedUnits, Commentf("expected %d, got %d", expectedUnits, keeper.lp.Units.Uint64()))
	c.Assert(keeper.pool.LPUnits.Equal(poolUnits), Equals, true, Commentf("expected %d, got %d", poolUnits.Uint64(), keeper.pool.LPUnits.Uint64()))
	c.Assert(keeper.na.Status == NodeDisabled, Equals, true)
}

func (s *HelperSuite) TestDollarInRune(c *C) {
	ctx, k := setupKeeperForTest(c)
	mgr := NewDummyMgrWithKeeper(k)
	busd, err := common.NewAsset("BNB.BUSD-BD1")
	c.Assert(err, IsNil)
	pool := NewPool()
	pool.Asset = busd
	pool.Status = PoolAvailable
	pool.BalanceRune = cosmos.NewUint(85515078103667)
	pool.BalanceAsset = cosmos.NewUint(709802235538353)
	c.Assert(k.SetPool(ctx, pool), IsNil)

	runeUSDPrice := telem(DollarInRune(ctx, mgr))
	c.Assert(runeUSDPrice, Equals, float32(0.12047733))
}

func (s *HelperSuite) TestTelem(c *C) {
	value := cosmos.NewUint(12047733)
	c.Assert(value.Uint64(), Equals, uint64(12047733))
	c.Assert(telem(value), Equals, float32(0.12047733))
}

type addGasFeesKeeperHelper struct {
	keeper.Keeper
	errGetNetwork bool
	errSetNetwork bool
	errGetPool    bool
	errSetPool    bool
}

func newAddGasFeesKeeperHelper(keeper keeper.Keeper) *addGasFeesKeeperHelper {
	return &addGasFeesKeeperHelper{
		Keeper: keeper,
	}
}

func (h *addGasFeesKeeperHelper) GetNetwork(ctx cosmos.Context) (Network, error) {
	if h.errGetNetwork {
		return Network{}, errKaboom
	}
	return h.Keeper.GetNetwork(ctx)
}

func (h *addGasFeesKeeperHelper) SetNetwork(ctx cosmos.Context, data Network) error {
	if h.errSetNetwork {
		return errKaboom
	}
	return h.Keeper.SetNetwork(ctx, data)
}

func (h *addGasFeesKeeperHelper) SetPool(ctx cosmos.Context, pool Pool) error {
	if h.errSetPool {
		return errKaboom
	}
	return h.Keeper.SetPool(ctx, pool)
}

func (h *addGasFeesKeeperHelper) GetPool(ctx cosmos.Context, asset common.Asset) (Pool, error) {
	if h.errGetPool {
		return Pool{}, errKaboom
	}
	return h.Keeper.GetPool(ctx, asset)
}

type addGasFeeTestHelper struct {
	ctx cosmos.Context
	na  NodeAccount
	mgr Manager
}

func newAddGasFeeTestHelper(c *C) addGasFeeTestHelper {
	ctx, mgr := setupManagerForTest(c)
	keeper := newAddGasFeesKeeperHelper(mgr.Keeper())
	mgr.K = keeper
	pool := NewPool()
	pool.Asset = common.BNBAsset
	pool.BalanceAsset = cosmos.NewUint(100 * common.One)
	pool.BalanceRune = cosmos.NewUint(100 * common.One)
	pool.Status = PoolAvailable
	c.Assert(mgr.Keeper().SetPool(ctx, pool), IsNil)

	poolBTC := NewPool()
	poolBTC.Asset = common.BTCAsset
	poolBTC.BalanceAsset = cosmos.NewUint(100 * common.One)
	poolBTC.BalanceRune = cosmos.NewUint(100 * common.One)
	poolBTC.Status = PoolAvailable
	c.Assert(mgr.Keeper().SetPool(ctx, poolBTC), IsNil)

	na := GetRandomValidatorNode(NodeActive)
	c.Assert(mgr.Keeper().SetNodeAccount(ctx, na), IsNil)
	yggVault := NewVault(ctx.BlockHeight(), ActiveVault, YggdrasilVault, na.PubKeySet.Secp256k1, common.Chains{common.BNBChain}.Strings(), []ChainContract{})
	c.Assert(mgr.Keeper().SetVault(ctx, yggVault), IsNil)
	version := GetCurrentVersion()
	constAccessor := constants.GetConstantValues(version)
	mgr.gasMgr = newGasMgrV94(constAccessor, keeper)
	return addGasFeeTestHelper{
		ctx: ctx,
		mgr: mgr,
		na:  na,
	}
}

func (s *HelperSuite) TestAddGasFees(c *C) {
	testCases := []struct {
		name        string
		txCreator   func(helper addGasFeeTestHelper) ObservedTx
		runner      func(helper addGasFeeTestHelper, tx ObservedTx) error
		expectError bool
		validator   func(helper addGasFeeTestHelper, c *C)
	}{
		{
			name: "empty Gas should just return nil",
			txCreator: func(helper addGasFeeTestHelper) ObservedTx {
				return GetRandomObservedTx()
			},

			expectError: false,
		},
		{
			name: "normal BNB gas",
			txCreator: func(helper addGasFeeTestHelper) ObservedTx {
				tx := ObservedTx{
					Tx: common.Tx{
						ID:          GetRandomTxHash(),
						Chain:       common.BNBChain,
						FromAddress: GetRandomBNBAddress(),
						ToAddress:   GetRandomBNBAddress(),
						Coins: common.Coins{
							common.NewCoin(common.BNBAsset, cosmos.NewUint(5*common.One)),
							common.NewCoin(common.BaseAsset(), cosmos.NewUint(8*common.One)),
						},
						Gas: common.Gas{
							common.NewCoin(common.BNBAsset, BNBGasFeeSingleton[0].Amount),
						},
						Memo: "",
					},
					Status:         types.Status_done,
					OutHashes:      nil,
					BlockHeight:    helper.ctx.BlockHeight(),
					Signers:        []string{helper.na.NodeAddress.String()},
					ObservedPubKey: helper.na.PubKeySet.Secp256k1,
				}
				return tx
			},
			runner: func(helper addGasFeeTestHelper, tx ObservedTx) error {
				return addGasFees(helper.ctx, helper.mgr, tx)
			},
			expectError: false,
			validator: func(helper addGasFeeTestHelper, c *C) {
				expected := common.NewCoin(common.BNBAsset, BNBGasFeeSingleton[0].Amount)
				c.Assert(helper.mgr.GasMgr().GetGas(), HasLen, 1)
				c.Assert(helper.mgr.GasMgr().GetGas()[0].Equals(expected), Equals, true)
			},
		},
		{
			name: "normal BTC gas",
			txCreator: func(helper addGasFeeTestHelper) ObservedTx {
				tx := ObservedTx{
					Tx: common.Tx{
						ID:          GetRandomTxHash(),
						Chain:       common.BTCChain,
						FromAddress: GetRandomBTCAddress(),
						ToAddress:   GetRandomBTCAddress(),
						Coins: common.Coins{
							common.NewCoin(common.BTCAsset, cosmos.NewUint(5*common.One)),
						},
						Gas: common.Gas{
							common.NewCoin(common.BTCAsset, cosmos.NewUint(2000)),
						},
						Memo: "",
					},
					Status:         types.Status_done,
					OutHashes:      nil,
					BlockHeight:    helper.ctx.BlockHeight(),
					Signers:        []string{helper.na.NodeAddress.String()},
					ObservedPubKey: helper.na.PubKeySet.Secp256k1,
				}
				return tx
			},
			runner: func(helper addGasFeeTestHelper, tx ObservedTx) error {
				return addGasFees(helper.ctx, helper.mgr, tx)
			},
			expectError: false,
			validator: func(helper addGasFeeTestHelper, c *C) {
				expected := common.NewCoin(common.BTCAsset, cosmos.NewUint(2000))
				c.Assert(helper.mgr.GasMgr().GetGas(), HasLen, 1)
				c.Assert(helper.mgr.GasMgr().GetGas()[0].Equals(expected), Equals, true)
			},
		},
	}
	for _, tc := range testCases {
		helper := newAddGasFeeTestHelper(c)
		tx := tc.txCreator(helper)
		var err error
		if tc.runner == nil {
			err = addGasFees(helper.ctx, helper.mgr, tx)
		} else {
			err = tc.runner(helper, tx)
		}

		if err != nil && !tc.expectError {
			c.Errorf("test case: %s,didn't expect error however it got : %s", tc.name, err)
			c.FailNow()
		}
		if err == nil && tc.expectError {
			c.Errorf("test case: %s, expect error however it didn't", tc.name)
			c.FailNow()
		}
		if !tc.expectError && tc.validator != nil {
			tc.validator(helper, c)
			continue
		}
	}
}

func (s *HelperSuite) TestEmitPoolStageCostEvent(c *C) {
	ctx, mgr := setupManagerForTest(c)
	emitPoolBalanceChangedEvent(ctx,
		NewPoolMod(common.BTCAsset, cosmos.NewUint(1000), false, cosmos.ZeroUint(), false), "test", mgr)
	found := false
	for _, e := range ctx.EventManager().Events() {
		if strings.EqualFold(e.Type, types.PoolBalanceChangeEventType) {
			found = true
			break
		}
	}
	c.Assert(found, Equals, true)
}

func (s *HelperSuite) TestIsLiquidityAuctionAndcheckLiquidityAuctionEnabled(c *C) {
	ctx, mgr := setupManagerForTest(c)
	txID := GetRandomTxHash()
	tx := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "swap:BNB.BNB:"+GetRandomBNBAddress().String())
	memo, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), tx.Memo)
	c.Assert(err, IsNil)
	m, err := getMsgSwapFromMemo(memo.(SwapMemo), NewObservedTx(tx, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	txAddLiquidity := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "add:BTC.BTC:"+GetRandomBaseAddress().String())
	memoAddExternal, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txAddLiquidity.Memo)
	c.Assert(err, IsNil)
	mAddExternal, err := getMsgAddLiquidityFromMemo(ctx,
		memoAddExternal.(AddLiquidityMemo),
		NewObservedTx(txAddLiquidity, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()),
		GetRandomBech32Addr(), 1)

	c.Assert(err, IsNil)
	txAddRUNE := common.NewTx(txID, GetRandomBaseAddress(), GetRandomBaseAddress(), common.NewCoins(common.NewCoin(common.BaseNative, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BaseNative, cosmos.NewUint(100)),
	}, "add:BTC.BTC:"+GetRandomBTCAddress().String())
	memoAddRUNE, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txAddRUNE.Memo)
	c.Assert(err, IsNil)
	mAddRUNE, err := getMsgAddLiquidityFromMemo(ctx,
		memoAddRUNE.(AddLiquidityMemo),
		NewObservedTx(txAddRUNE, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()),
		GetRandomBech32Addr(), 1)
	c.Assert(err, IsNil)

	mgr.Keeper().SetTHORName(ctx, THORName{
		Name:              "testtest",
		ExpireBlockHeight: ctx.BlockHeight() + 1024,
		Owner:             GetRandomBech32Addr(),
		PreferredAsset:    common.BNBAsset,
		Aliases: []THORNameAlias{
			{
				Chain:   common.BNBChain,
				Address: GetRandomBNBAddress(),
			},
		},
	})
	txWithThorname := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "swap:BNB.BNB:testtest")
	memoWithThorname, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txWithThorname.Memo)
	c.Assert(err, IsNil)
	mWithThorname, err := getMsgSwapFromMemo(memoWithThorname.(SwapMemo), NewObservedTx(txWithThorname, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	txSynth := common.NewTx(txID, GetRandomBaseAddress(), GetRandomBaseAddress(),
		common.NewCoins(common.NewCoin(common.BNBAsset.GetSyntheticAsset(), cosmos.NewUint(100))),
		common.Gas{common.NewCoin(common.BNBAsset, cosmos.NewUint(100))},
		"swap:ETH.ETH:"+GetRandomBaseAddress().String())
	memoRedeemSynth, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txSynth.Memo)
	c.Assert(err, IsNil)
	mRedeemSynth, err := getMsgSwapFromMemo(memoRedeemSynth.(SwapMemo), NewObservedTx(txSynth, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	c.Assert(isLiquidityAuction(ctx, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, m, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddExternal, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddRUNE, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mWithThorname, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mRedeemSynth, mgr), Equals, false)

	// Set BlockHeight to 1 to insure we still are on LA
	ctx = ctx.WithBlockHeight(1)
	mgr.Keeper().SetMimir(ctx, "LiquidityAuction", 1)
	c.Assert(isLiquidityAuction(ctx, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, m, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddExternal, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddRUNE, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mRedeemSynth, mgr), Equals, true)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "LiquidityAuction"), IsNil)

	// Set BlockHeight to 80, below LA
	ctx = ctx.WithBlockHeight(80)
	mgr.Keeper().SetMimir(ctx, "LiquidityAuction", 100)
	c.Assert(isLiquidityAuction(ctx, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, m, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddExternal, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mAddRUNE, mgr), Equals, false)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(checkLiquidityAuctionEnabled(ctx, mRedeemSynth, mgr), Equals, true)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "LiquidityAuction"), IsNil)
}

func (s *HelperSuite) TestIsTradingHalt(c *C) {
	ctx, mgr := setupManagerForTest(c)
	txID := GetRandomTxHash()
	tx := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "swap:BNB.BNB:"+GetRandomBNBAddress().String())
	memo, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), tx.Memo)
	c.Assert(err, IsNil)
	m, err := getMsgSwapFromMemo(memo.(SwapMemo), NewObservedTx(tx, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	txAddLiquidity := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "add:BTC.BTC:"+GetRandomBaseAddress().String())
	memoAddExternal, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txAddLiquidity.Memo)
	c.Assert(err, IsNil)
	mAddExternal, err := getMsgAddLiquidityFromMemo(ctx,
		memoAddExternal.(AddLiquidityMemo),
		NewObservedTx(txAddLiquidity, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()),
		GetRandomBech32Addr(), 0)

	c.Assert(err, IsNil)
	txAddRUNE := common.NewTx(txID, GetRandomBaseAddress(), GetRandomBaseAddress(), common.NewCoins(common.NewCoin(common.BaseNative, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BaseNative, cosmos.NewUint(100)),
	}, "add:BTC.BTC:"+GetRandomBTCAddress().String())
	memoAddRUNE, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txAddRUNE.Memo)
	c.Assert(err, IsNil)
	mAddRUNE, err := getMsgAddLiquidityFromMemo(ctx,
		memoAddRUNE.(AddLiquidityMemo),
		NewObservedTx(txAddRUNE, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()),
		GetRandomBech32Addr(), 0)
	c.Assert(err, IsNil)

	mgr.Keeper().SetTHORName(ctx, THORName{
		Name:              "testtest",
		ExpireBlockHeight: ctx.BlockHeight() + 1024,
		Owner:             GetRandomBech32Addr(),
		PreferredAsset:    common.BNBAsset,
		Aliases: []THORNameAlias{
			{
				Chain:   common.BNBChain,
				Address: GetRandomBNBAddress(),
			},
		},
	})
	txWithThorname := common.NewTx(txID, GetRandomBTCAddress(), GetRandomBTCAddress(), common.NewCoins(common.NewCoin(common.BTCAsset, cosmos.NewUint(100))), common.Gas{
		common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
	}, "swap:BNB.BNB:testtest")
	memoWithThorname, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txWithThorname.Memo)
	c.Assert(err, IsNil)
	mWithThorname, err := getMsgSwapFromMemo(memoWithThorname.(SwapMemo), NewObservedTx(txWithThorname, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	txSynth := common.NewTx(txID, GetRandomBaseAddress(), GetRandomBaseAddress(),
		common.NewCoins(common.NewCoin(common.BNBAsset.GetSyntheticAsset(), cosmos.NewUint(100))),
		common.Gas{common.NewCoin(common.BNBAsset, cosmos.NewUint(100))},
		"swap:ETH.ETH:"+GetRandomBaseAddress().String())
	memoRedeemSynth, err := ParseMemoWithTHORNames(ctx, mgr.Keeper(), txSynth.Memo)
	c.Assert(err, IsNil)
	mRedeemSynth, err := getMsgSwapFromMemo(memoRedeemSynth.(SwapMemo), NewObservedTx(txSynth, ctx.BlockHeight(), GetRandomPubKey(), ctx.BlockHeight()), GetRandomBech32Addr())
	c.Assert(err, IsNil)

	c.Assert(isTradingHalt(ctx, m, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mAddExternal, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mAddRUNE, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mWithThorname, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mRedeemSynth, mgr), Equals, false)

	mgr.Keeper().SetMimir(ctx, "HaltTrading", 1)
	c.Assert(isTradingHalt(ctx, m, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddExternal, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddRUNE, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mRedeemSynth, mgr), Equals, true)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "HaltTrading"), IsNil)

	mgr.Keeper().SetMimir(ctx, "HaltBNBTrading", 1)
	c.Assert(isTradingHalt(ctx, m, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddExternal, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mAddRUNE, mgr), Equals, false)
	c.Assert(isTradingHalt(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mRedeemSynth, mgr), Equals, true)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "HaltBNBTrading"), IsNil)

	mgr.Keeper().SetMimir(ctx, "HaltBTCTrading", 1)
	c.Assert(isTradingHalt(ctx, m, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddExternal, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddRUNE, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mRedeemSynth, mgr), Equals, false)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "HaltBTCTrading"), IsNil)

	mgr.Keeper().SetMimir(ctx, "SolvencyHaltBTCChain", 1)
	c.Assert(isTradingHalt(ctx, m, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddExternal, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mAddRUNE, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mWithThorname, mgr), Equals, true)
	c.Assert(isTradingHalt(ctx, mRedeemSynth, mgr), Equals, false)
	c.Assert(mgr.Keeper().DeleteMimir(ctx, "SolvencyHaltBTCChain"), IsNil)
}

func (s *HelperSuite) TestUpdateTxOutGas(c *C) {
	ctx, mgr := setupManagerForTest(c)

	// Create ObservedVoter and add a TxOut
	txVoter := GetRandomObservedTxVoter()
	txOut := GetRandomTxOutItem()
	txVoter.Actions = append(txVoter.Actions, txOut)
	mgr.Keeper().SetObservedTxInVoter(ctx, txVoter)

	// Try to set new gas, should return error as TxOut InHash doesn't match
	newGas := common.Gas{common.NewCoin(common.RUNEAsset, cosmos.NewUint(2000000))}
	err := updateTxOutGas(ctx, mgr.K, txOut, newGas)
	c.Assert(err.Error(), Equals, fmt.Sprintf("fail to find tx out in ObservedTxVoter %s", txOut.InHash))

	// Update TxOut InHash to match, should update gas
	txOut.InHash = txVoter.TxID
	txVoter.Actions[1] = txOut
	mgr.Keeper().SetObservedTxInVoter(ctx, txVoter)

	// Err should be Nil
	err = updateTxOutGas(ctx, mgr.K, txOut, newGas)
	c.Assert(err, IsNil)

	// Keeper should have updated gas of TxOut in Actions
	txVoter, err = mgr.Keeper().GetObservedTxInVoter(ctx, txVoter.TxID)
	c.Assert(err, IsNil)

	didUpdate := false
	for _, item := range txVoter.Actions {
		if item.Equals(txOut) && item.MaxGas.Equals(newGas) {
			didUpdate = true
			break
		}
	}

	c.Assert(didUpdate, Equals, true)
}

func (s *HelperSuite) TestIsPeriodLastBlock(c *C) {
	ctx, _ := setupManagerForTest(c)
	var blockVar uint64

	blockVar = 10
	ctx = ctx.WithBlockHeight(10)
	result := IsPeriodLastBlock(ctx, blockVar)
	c.Assert(result, Equals, true)

	blockVar = 100
	ctx = ctx.WithBlockHeight(100)
	result = IsPeriodLastBlock(ctx, blockVar)
	c.Assert(result, Equals, true)

	blockVar = 90
	ctx = ctx.WithBlockHeight(89)
	result = IsPeriodLastBlock(ctx, blockVar)
	c.Assert(result, Equals, false)

	blockVar = 100
	ctx = ctx.WithBlockHeight(101)
	result = IsPeriodLastBlock(ctx, blockVar)
	c.Assert(result, Equals, false)
}

func (s *HelperSuite) TestCalculateMayaFundPercentage(c *C) {
	_, mgr := setupManagerForTest(c)
	inGas := common.NewCoin(common.BaseNative, cosmos.NewUint(100))

	outGas, mayaGas := CalculateMayaFundPercentage(inGas, mgr)
	c.Assert(outGas.Amount.Equal(cosmos.NewUint(90)), Equals, true)
	c.Assert(mayaGas.Amount.Equal(cosmos.NewUint(10)), Equals, true)
}

func (s *HelperSuite) TestRemoveBondAddress(c *C) {
	ctx, mgr := setupManagerForTest(c)
	addr := GetRandomBaseAddress()

	btcPool := NewPool()
	btcPool.Asset = common.BTCAsset
	btcPool.Status = PoolAvailable
	btcPool.BalanceRune = cosmos.NewUint(10000 * common.One)
	btcPool.BalanceAsset = cosmos.NewUint(10000 * common.One)
	btcPool.LPUnits = cosmos.NewUint(10000 * common.One)
	c.Assert(mgr.Keeper().SetPool(ctx, btcPool), IsNil)

	btcLP := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  addr,
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLP)

	c.Assert(removeBondAddress(ctx, mgr, addr), IsNil)
	liquidityProviders, err := mgr.Keeper().GetLiquidityProviderByAssets(ctx, LiquidityPools, addr)
	c.Assert(err, IsNil)

	for _, liquidityProvider := range liquidityProviders {
		c.Assert(liquidityProvider.NodeBondAddress, IsNil)
	}
}

func (s *HelperSuite) TestisWithDrawDaysLimit(c *C) {
	ctx, mgr := setupManagerForTest(c)
	ctx = ctx.WithBlockHeight(100)
	cv := mgr.GetConstants()

	btcPool := NewPool()
	btcPool.Asset = common.BTCAsset
	btcPool.Status = PoolAvailable
	btcPool.BalanceRune = cosmos.NewUint(10000 * common.One)
	btcPool.BalanceAsset = cosmos.NewUint(10000 * common.One)
	btcPool.LPUnits = cosmos.NewUint(10000 * common.One)
	c.Assert(mgr.Keeper().SetPool(ctx, btcPool), IsNil)

	btcLPNoTier := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPNoTier)
	// Test with no tier and ctx block = 100
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPNoTier.RuneAddress), Equals, false)

	btcLPTier1 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier1)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier1.RuneAddress, 1), IsNil)
	// Test with tier 1 and ctx block = 100
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier1.RuneAddress), Equals, true)

	btcLPTier2 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier2)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier2.RuneAddress, 2), IsNil)
	// Test with tier 2 and ctx block = 100
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier2.RuneAddress), Equals, true)

	btcLPTier3 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier3)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier3.RuneAddress, 3), IsNil)
	// Test with tier 3 and ctx block = 100
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier3.RuneAddress), Equals, true)

	// Tier 1 days off, set ctx block = 2,721,600 + 1 ((WithdrawDaysTier1 * BlocksPerDay) + 1)
	ctx = ctx.WithBlockHeight(2_721_601)
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier1.RuneAddress), Equals, false)
	// Tier 2 days off, set ctx block = 907,200 + 1 ((WithdrawDaysTier2 * BlocksPerDay) + 1)
	ctx = ctx.WithBlockHeight(907_201)
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier2.RuneAddress), Equals, false)
	// Tier 3 days off, set ctx block = 302,400 + 1 ((WithdrawDaysTier3 * BlocksPerDay) + 1)
	ctx = ctx.WithBlockHeight(302_401)
	c.Assert(isWithDrawDaysLimit(ctx, mgr, cv, btcLPTier3.RuneAddress), Equals, false)
}

func (s *HelperSuite) TestgetWithdrawLimit(c *C) {
	ctx, mgr := setupManagerForTest(c)
	cv := mgr.GetConstants()

	btcPool := NewPool()
	btcPool.Asset = common.BTCAsset
	btcPool.Status = PoolAvailable
	btcPool.BalanceRune = cosmos.NewUint(10000 * common.One)
	btcPool.BalanceAsset = cosmos.NewUint(10000 * common.One)
	btcPool.LPUnits = cosmos.NewUint(10000 * common.One)
	c.Assert(mgr.Keeper().SetPool(ctx, btcPool), IsNil)

	btcLPNoTier := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPNoTier)
	// No tier, we should expect an error
	_, err := getWithdrawLimit(ctx, mgr, cv, btcLPNoTier.RuneAddress)
	c.Assert(err, Equals, errInvalidTier)

	btcLPTier1 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier1)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier1.RuneAddress, 1), IsNil)
	// Test tier 1 with value of WithdrawLimitTier1
	withdrawLimit, err := getWithdrawLimit(ctx, mgr, cv, btcLPTier1.RuneAddress)
	c.Assert(err, IsNil)
	c.Assert(withdrawLimit, Equals, int64(50))

	btcLPTier2 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier2)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier2.RuneAddress, 2), IsNil)
	// Test tier 2 wit value of WithdrawLimitTier2
	withdrawLimit, err = getWithdrawLimit(ctx, mgr, cv, btcLPTier2.RuneAddress)
	c.Assert(err, IsNil)
	c.Assert(withdrawLimit, Equals, int64(150))

	btcLPTier3 := LiquidityProvider{
		Asset:        common.BTCAsset,
		RuneAddress:  GetRandomBaseAddress(),
		AssetAddress: GetRandomBTCAddress(),
		PendingRune:  cosmos.ZeroUint(),
		Units:        cosmos.NewUint(2000 * common.One),
	}
	mgr.Keeper().SetLiquidityProvider(ctx, btcLPTier3)
	c.Assert(mgr.Keeper().SetLiquidityAuctionTier(ctx, btcLPTier3.RuneAddress, 3), IsNil)
	// Test tier 3 with value of WithdrawLimitTier3
	withdrawLimit, err = getWithdrawLimit(ctx, mgr, cv, btcLPTier3.RuneAddress)
	c.Assert(err, IsNil)
	c.Assert(withdrawLimit, Equals, int64(450))
}

func (s *HelperSuite) TestPOLPoolValue(c *C) {
	ctx, mgr := setupManagerForTest(c)

	polAddress, err := mgr.Keeper().GetModuleAddress(ReserveName)
	c.Assert(err, IsNil)

	btcPool := NewPool()
	btcPool.Asset = common.BTCAsset
	btcPool.BalanceRune = cosmos.NewUint(2000 * common.One)
	btcPool.BalanceAsset = cosmos.NewUint(20 * common.One)
	btcPool.LPUnits = cosmos.NewUint(1600)
	c.Assert(mgr.Keeper().SetPool(ctx, btcPool), IsNil)

	coin := common.NewCoin(common.BTCAsset.GetSyntheticAsset(), cosmos.NewUint(10*common.One))
	c.Assert(mgr.Keeper().MintToModule(ctx, ModuleName, coin), IsNil)

	lps := LiquidityProviders{
		{
			Asset:             btcPool.Asset,
			RuneAddress:       GetRandomBNBAddress(),
			AssetAddress:      GetRandomBTCAddress(),
			LastAddHeight:     5,
			Units:             btcPool.LPUnits.QuoUint64(2),
			PendingRune:       cosmos.ZeroUint(),
			PendingAsset:      cosmos.ZeroUint(),
			AssetDepositValue: cosmos.ZeroUint(),
			RuneDepositValue:  cosmos.ZeroUint(),
		},
		{
			Asset:             btcPool.Asset,
			RuneAddress:       polAddress,
			AssetAddress:      common.NoAddress,
			LastAddHeight:     10,
			Units:             btcPool.LPUnits.QuoUint64(2),
			PendingRune:       cosmos.ZeroUint(),
			PendingAsset:      cosmos.ZeroUint(),
			AssetDepositValue: cosmos.ZeroUint(),
			RuneDepositValue:  cosmos.ZeroUint(),
		},
	}
	for _, lp := range lps {
		mgr.Keeper().SetLiquidityProvider(ctx, lp)
	}

	value, err := polPoolValue(ctx, mgr)
	c.Assert(err, IsNil)
	c.Check(value.Uint64(), Equals, uint64(150023441162), Commentf("%d", value.Uint64()))
}

func (s *HelperSuite) TestSecurityBond(c *C) {
	ctx, _ := setupManagerForTest(c)
	nas := make(NodeAccounts, 0)
	keeper := &TestHelpersKeeper{
		nas: nas,
	}
	mgr := NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(0), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(10), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(30), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(30), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(60), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(50), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(100), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(50), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(60), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getEffectiveSecurityBond(ctx, mgr, nas).Uint64(), Equals, uint64(100), Commentf("%d", getEffectiveSecurityBond(ctx, mgr, nas).Uint64()))
}

func (s *HelperSuite) TestGetHardBondCap(c *C) {
	ctx, _ := setupManagerForTest(c)
	nas := make(NodeAccounts, 0)
	keeper := &TestHelpersKeeper{
		nas: nas,
	}
	mgr := NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(0), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(10), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(20), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(20), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(30), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(50), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(40), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))

	nas = NodeAccounts{
		NodeAccount{Bond: cosmos.NewUint(10), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(20), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(30), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(40), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(50), BondAddress: GetRandomBaseAddress()},
		NodeAccount{Bond: cosmos.NewUint(60), BondAddress: GetRandomBaseAddress()},
	}
	keeper = &TestHelpersKeeper{
		nas: nas,
	}
	mgr = NewDummyMgrWithKeeper(keeper)
	c.Assert(getHardBondCap(ctx, mgr, nas).Uint64(), Equals, uint64(40), Commentf("%d", getHardBondCap(ctx, mgr, nas).Uint64()))
}

func (HandlerSuite) TestIsSignedByActiveNodeAccounts(c *C) {
	ctx, mgr := setupManagerForTest(c)

	r := isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{})
	c.Check(r, Equals, false,
		Commentf("empty signers should return false"))

	nodeAddr := GetRandomBech32Addr()
	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{nodeAddr})
	c.Check(r, Equals, false,
		Commentf("empty node account should return false"))

	nodeAccount1 := GetRandomValidatorNode(NodeWhiteListed)
	c.Assert(mgr.Keeper().SetNodeAccount(ctx, nodeAccount1), IsNil)
	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{nodeAccount1.NodeAddress})
	c.Check(r, Equals, false,
		Commentf("non-active node account should return false"))

	nodeAccount1.Status = NodeActive
	c.Assert(mgr.Keeper().SetNodeAccount(ctx, nodeAccount1), IsNil)
	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{nodeAccount1.NodeAddress})
	c.Check(r, Equals, true,
		Commentf("active node account should return true"))

	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{nodeAccount1.NodeAddress, nodeAddr})
	c.Check(r, Equals, false,
		Commentf("should return false if any signer is not an active validator"))

	nodeAccount1.Type = NodeTypeVault
	c.Assert(mgr.Keeper().SetNodeAccount(ctx, nodeAccount1), IsNil)
	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{nodeAccount1.NodeAddress})
	c.Check(r, Equals, false,
		Commentf("non-validator node should return false"))

	asgardAddr := mgr.Keeper().GetModuleAccAddress(AsgardName)
	r = isSignedByActiveNodeAccounts(ctx, mgr.Keeper(), []cosmos.AccAddress{asgardAddr})
	c.Check(r, Equals, true,
		Commentf("asgard module address should return true"))
}
