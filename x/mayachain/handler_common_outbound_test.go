package mayachain

import (
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gopkg.in/check.v1"
	. "gopkg.in/check.v1"
)

type HandlerCommonOutboundSuite struct{}

var _ = Suite(&HandlerCommonOutboundSuite{})

func (s *HandlerCommonOutboundSuite) TestSplitCloutEvenDistribution(c *check.C) {
	clout1 := cosmos.NewUint(50)
	clout2 := cosmos.NewUint(50)
	spent := cosmos.NewUint(60)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.String(), check.Equals, "30")
	c.Assert(split2.String(), check.Equals, "30")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutExcessSpent(c *check.C) {
	clout1 := cosmos.NewUint(50)
	clout2 := cosmos.NewUint(50)
	spent := cosmos.NewUint(120)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.String(), check.Equals, "50")
	c.Assert(split2.String(), check.Equals, "50")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutInsufficientFirstClout(c *check.C) {
	clout1 := cosmos.NewUint(20)
	clout2 := cosmos.NewUint(80)
	spent := cosmos.NewUint(60)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.String(), check.Equals, "20")
	c.Assert(split2.String(), check.Equals, "40")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutInsufficientSecondClout(c *check.C) {
	clout1 := cosmos.NewUint(80)
	clout2 := cosmos.NewUint(20)
	spent := cosmos.NewUint(60)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.String(), check.Equals, "40")
	c.Assert(split2.String(), check.Equals, "20")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutSpentIsZero(c *check.C) {
	clout1 := cosmos.NewUint(50)
	clout2 := cosmos.NewUint(50)
	spent := cosmos.NewUint(0)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.IsZero(), check.Equals, true)
	c.Assert(split2.IsZero(), check.Equals, true)
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutOneSideIsZero(c *check.C) {
	clout1 := cosmos.NewUint(0)
	clout2 := cosmos.NewUint(100)
	spent := cosmos.NewUint(60)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.IsZero(), check.Equals, true)
	c.Assert(split2.String(), check.Equals, "60")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutBoundaryCondition(c *check.C) {
	clout1 := cosmos.NewUint(1)
	clout2 := cosmos.NewUint(100000000000)
	spent := cosmos.NewUint(2)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.String(), check.Equals, "1")
	c.Assert(split2.String(), check.Equals, "1")
}

func (s *HandlerCommonOutboundSuite) TestSplitCloutBothCloutsZero(c *check.C) {
	clout1 := cosmos.ZeroUint()
	clout2 := cosmos.ZeroUint()
	spent := cosmos.NewUint(60)

	split1, split2 := calcReclaim(clout1, clout2, spent)

	c.Assert(split1.IsZero(), check.Equals, true)
	c.Assert(split2.IsZero(), check.Equals, true)
}

func (s *HandlerCommonOutboundSuite) TestHandleMatchesVaultPubKeyEddsa(c *C) {
	ctx, keeper := setupKeeperForTest(c)
	handler := NewCommonOutboundTxHandler(NewDummyMgrWithKeeper(keeper))

	inTxID := GetRandomTxHash()
	outTxID := GetRandomTxHash()
	fromAddr := GetRandomBNBAddress()
	toAddr := GetRandomBNBAddress()

	vaultPubKey := GetRandomPubKey()
	observedPubKey := GetRandomPubKey()
	for observedPubKey.Equals(vaultPubKey) {
		observedPubKey = GetRandomPubKey()
	}

	coin := common.NewCoin(common.BNBAsset, cosmos.NewUint(1234567))
	gas := common.Gas{common.NewCoin(common.BNBAsset, cosmos.ZeroUint())}
	memo := "OUT:test-vault-pubkey-eddsa"
	tx := common.NewTx(outTxID, fromAddr, toAddr, common.Coins{coin}, gas, memo)
	observed := NewObservedTx(tx, ctx.BlockHeight(), observedPubKey, ctx.BlockHeight())

	action := TxOutItem{
		Chain:            common.BNBChain,
		ToAddress:        toAddr,
		VaultPubKey:      vaultPubKey,
		VaultPubKeyEddsa: observedPubKey,
		Coin:             coin,
		Memo:             memo,
		MaxGas:           gas,
		InHash:           inTxID,
	}

	voter := ObservedTxVoter{
		TxID:            inTxID,
		Tx:              observed,
		Height:          ctx.BlockHeight(),
		FinalisedHeight: ctx.BlockHeight(),
		OutboundHeight:  ctx.BlockHeight(),
		Txs:             ObservedTxs{observed},
		Actions:         []TxOutItem{action},
	}
	keeper.SetObservedTxInVoter(ctx, voter)

	txOut := &TxOut{
		Height:  ctx.BlockHeight(),
		TxArray: []TxOutItem{action},
	}
	c.Assert(keeper.SetTxOut(ctx, txOut), IsNil)

	res, err := handler.handle(ctx, observed, inTxID)
	c.Assert(err, IsNil)
	c.Assert(res, NotNil)

	stored, err := keeper.GetTxOut(ctx, txOut.Height)
	c.Assert(err, IsNil)
	c.Assert(stored.TxArray, HasLen, 1)
	c.Assert(stored.TxArray[0].OutHash.Equals(outTxID), Equals, true)
}

func (s *HandlerCommonOutboundSuite) TestZecOutTxAddressesNormalization(c *C) {
	c.Assert(zec.InitZec(), IsNil)

	type vectors struct {
		from string
		tex  string
		ua   string
	}

	var vec vectors
	switch common.CurrentChainNetwork {
	case common.MainNet:
		vec = vectors{
			from: "t1aJu87TESh1aWd5pZSAd71XWnCRNfc1N4Y",
			tex:  "tex1s2rt77ggv6q989lr49rkgzmh5slsksa9khdgte",
			ua:   "u1fcwchlpy2u0t9hdl8wcku8dmvrhwz6lk0jwj2z56ylxhacpn9jnx5sgftx8kv7s97ay37gclcm495panxkz0pyq5479s7vnr90a03sdppp4mupw6vmesh7sf2ym99f4gjl9utaw4eyup53vn7hthu7shms0ct79876xtjk7r8qg4p582",
		}
	case common.MockNet:
		vec = vectors{
			from: "tmPqRmAf3fPtBBCbHigHbXCt4dP9B9LA5ua",
			tex:  "texregtest1syxf0pmzxlp0s6dx43fdtw5t67cmdzun9290lw",
			ua:   "uregtest177ng78krqe8mz8qhme9lj6jndp58m6z459ve4w08gekk5098y4yeskaghjgt9ruz6da60875z0hr4k8cftdszhqgxyzwmuse9rqn2f540rnch6ud93lzt5nqv74evamnry726exlyle7wfjwy3ucf4t0tz85vgrpv276sjh5lj7r79qjjd7a8fxrh3s2cpejj8l2m26mr3v7xdy2e04",
		}
	default:
		c.Skip("ZEC normalization test unsupported for this network")
	}

	destinations := []struct {
		name string
		addr common.Address
	}{
		{name: "tex_to_transparent", addr: common.Address(vec.tex)},
		{name: "ua_to_shielded_component", addr: common.Address(vec.ua)},
	}

	for _, tc := range destinations {
		c.Logf("case: %s", tc.name)
		ctx, keeper := setupKeeperForTest(c)
		handler := NewCommonOutboundTxHandler(NewDummyMgrWithKeeper(keeper))

		normalized := tc.addr.NormalizeZcashAddressForOutbound()
		c.Assert(normalized.Equals(tc.addr), Equals, false, Commentf("expected normalized receiver to differ for %s", tc.name))

		inTxID := GetRandomTxHash()
		txID := GetRandomTxHash()
		amount := cosmos.NewUint(123456789)
		memo := "OUT:" + tc.name

		fromAddr := common.Address(vec.from)
		coin := common.NewCoin(common.ZECAsset, amount)
		txGas := common.Gas{common.NewCoin(common.ZECAsset, cosmos.ZeroUint())}
		maxGas := common.Gas{common.NewCoin(common.ZECAsset, cosmos.ZeroUint())}
		vaultPK := GetRandomPubKey()

		tx := common.NewTx(txID, fromAddr, normalized, common.Coins{coin}, txGas, memo)
		observed := NewObservedTx(tx, ctx.BlockHeight(), vaultPK, ctx.BlockHeight())

		action := TxOutItem{
			Chain:       common.ZECChain,
			ToAddress:   tc.addr,
			VaultPubKey: vaultPK,
			Coin:        coin,
			Memo:        memo,
			MaxGas:      maxGas,
			InHash:      inTxID,
		}

		voter := ObservedTxVoter{
			TxID:            inTxID,
			Tx:              observed,
			Height:          ctx.BlockHeight(),
			FinalisedHeight: ctx.BlockHeight(),
			OutboundHeight:  ctx.BlockHeight(),
			Txs:             ObservedTxs{observed},
			Actions:         []TxOutItem{action},
		}
		keeper.SetObservedTxInVoter(ctx, voter)

		txOut := &TxOut{
			Height:  ctx.BlockHeight(),
			TxArray: []TxOutItem{action},
		}
		c.Assert(keeper.SetTxOut(ctx, txOut), IsNil)

		res, err := handler.handle(ctx, observed, inTxID)
		c.Assert(err, IsNil)
		c.Assert(res, NotNil)

		stored, err := keeper.GetTxOut(ctx, txOut.Height)
		c.Assert(err, IsNil)
		c.Assert(stored.TxArray, HasLen, 1)
		c.Assert(stored.TxArray[0].OutHash.Equals(tx.ID), Equals, true, Commentf("normalized address match failed for %s", tc.name))
	}
}
