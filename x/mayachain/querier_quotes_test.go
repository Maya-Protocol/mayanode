package mayachain

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	. "gopkg.in/check.v1"

	abci "github.com/tendermint/tendermint/abci/types"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
	openapi "gitlab.com/mayachain/mayanode/openapi/gen"
	"gitlab.com/mayachain/mayanode/x/mayachain/keeper"
)

type QuerierQuotesSuite struct {
	ctx cosmos.Context
	mgr *Mgrs
	k   keeper.Keeper
}

var _ = Suite(&QuerierQuotesSuite{})

func (s *QuerierQuotesSuite) SetUpTest(c *C) {
	s.ctx, s.mgr = setupManagerForTest(c)
	s.k = s.mgr.Keeper()

	// Create an active vault for quote queries
	pubKey := GetRandomPubKey()
	chains := common.Chains{
		common.BTCChain,
		common.ETHChain,
		common.ARBChain,
		common.ZECChain,
		common.DASHChain,
	}
	vault := NewVault(s.ctx.BlockHeight(), ActiveVault, AsgardVault, pubKey, chains.Strings(), []ChainContract{})
	c.Assert(s.k.SetVault(s.ctx, vault), IsNil)

	// Setup a node account for queries
	nodeAccount := GetRandomValidatorNode(NodeActive)
	c.Assert(s.k.SetNodeAccount(s.ctx, nodeAccount), IsNil)
}

func (s *QuerierQuotesSuite) setupZecSwapContext(c *C) {
	// Ensure ZEC chain has gas info and a usable pool depth for swap simulation
	c.Assert(s.k.SaveNetworkFee(s.ctx, common.ZECChain, NetworkFee{
		Chain:              common.ZECChain,
		TransactionSize:    1,
		TransactionFeeRate: 10_000,
	}), IsNil)

	pool := NewPool()
	pool.Asset = common.ZECAsset
	pool.BalanceAsset = cosmos.NewUint(1_000_000_000)
	pool.BalanceCacao = cosmos.NewUint(100_000_000_000)
	pool.LPUnits = cosmos.NewUint(1_000_000_000)
	pool.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, pool), IsNil)

	// Seed the active Asgard vault with ZEC so outbound simulation can succeed
	vaults, err := s.k.GetAsgardVaultsByStatus(s.ctx, ActiveVault)
	c.Assert(err, IsNil)
	c.Assert(len(vaults) > 0, Equals, true)
	vault := vaults[0]
	vault.AddFunds(common.Coins{
		common.NewCoin(common.ZECAsset, cosmos.NewUint(1_000_000_000)), // 10 ZEC
	})
	c.Assert(s.k.SetVault(s.ctx, vault), IsNil)
}

// TestQuoteInboundInfo_ZECMaxConfirmation tests that ZEC chain respects MaxConfirmations-ZEC mimir
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ZECMaxConfirmation(c *C) {
	chain := common.ZECChain
	asset := common.ZECAsset
	amount := cosmos.NewUint(10000000 * common.One) // Large amount

	// Calculate expected confirmations without max cap
	confMul := int64(constants.MaxBasisPts)
	confValue := common.GetUncappedShare(
		cosmos.NewUint(uint64(confMul)),
		cosmos.NewUint(constants.MaxBasisPts),
		cosmos.NewUint(uint64(chain.DefaultCoinbase())*common.One),
	)
	expectedConfirmationsUncapped := amount.Quo(confValue).BigInt().Int64()
	if !amount.Mod(confValue).IsZero() {
		expectedConfirmationsUncapped++
	}

	// Test without max confirmation set - should get uncapped value or floor (whichever is higher)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	if expectedConfirmationsUncapped < 1 {
		c.Assert(confirmations, Equals, int64(1), Commentf("ZEC should have minimum 1 confirmation"))
	} else {
		c.Assert(confirmations, Equals, expectedConfirmationsUncapped, Commentf("Expected %d, got %d", expectedConfirmationsUncapped, confirmations))
	}

	// Set MaxConfirmations-ZEC to 5
	s.k.SetMimir(s.ctx, "MaxConfirmations-ZEC", 5)

	// Test with max confirmation set - should be capped at 5
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, int64(5), Commentf("Confirmations should be capped at MaxConfirmations-ZEC value"))

	// Test with very small amount - should respect floor of 1
	smallAmount := cosmos.NewUint(1000)
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, smallAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations >= 1, Equals, true, Commentf("ZEC should have minimum 1 confirmation, got %d", confirmations))
}

// TestQuoteInboundInfo_DASHMaxConfirmation tests that DASH chain respects MaxConfirmations-DASH mimir
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_DASHMaxConfirmation(c *C) {
	chain := common.DASHChain
	asset := common.DASHAsset
	amount := cosmos.NewUint(10000000 * common.One) // Large amount

	// Calculate expected confirmations without max cap
	confMul := int64(constants.MaxBasisPts)
	confValue := common.GetUncappedShare(
		cosmos.NewUint(uint64(confMul)),
		cosmos.NewUint(constants.MaxBasisPts),
		cosmos.NewUint(uint64(chain.DefaultCoinbase())*common.One),
	)
	expectedConfirmationsUncapped := amount.Quo(confValue).BigInt().Int64()
	if !amount.Mod(confValue).IsZero() {
		expectedConfirmationsUncapped++
	}

	// Test without max confirmation set - should get uncapped value or floor (whichever is higher)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	if expectedConfirmationsUncapped < 2 {
		c.Assert(confirmations, Equals, int64(2), Commentf("DASH should have minimum 2 confirmations"))
	} else {
		c.Assert(confirmations, Equals, expectedConfirmationsUncapped, Commentf("Expected %d, got %d", expectedConfirmationsUncapped, confirmations))
	}

	// Set MaxConfirmations-DASH to 10
	s.k.SetMimir(s.ctx, "MaxConfirmations-DASH", 10)

	// Test with max confirmation set - should be capped at 10
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, int64(10), Commentf("Confirmations should be capped at MaxConfirmations-DASH value"))

	// Test with very small amount - should respect floor of 2
	smallAmount := cosmos.NewUint(1000)
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, smallAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations >= 2, Equals, true, Commentf("DASH should have minimum 2 confirmations, got %d", confirmations))
}

// TestQuoteInboundInfo_ARBInstantFinality tests that ARB has instant finality (no confirmation floor)
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ARBInstantFinality(c *C) {
	chain := common.ARBChain
	asset := common.AETHAsset // ARB chain gas asset

	// Test with small amount - should allow 0 confirmations (instant finality)
	smallAmount := cosmos.NewUint(100)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, smallAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations >= 0, Equals, true, Commentf("ARB should allow 0 confirmations (instant finality), got %d", confirmations))
	// ARB has instant finality, so 0 confirmations is valid
}

// TestQuoteInboundInfo_ZECConfirmationFloor tests that ZEC has minimum 1 confirmation
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ZECConfirmationFloor(c *C) {
	chain := common.ZECChain
	asset := common.ZECAsset

	// Test with dust amount - should get minimum 1 confirmation
	dustAmount := cosmos.NewUint(1)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, dustAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, int64(1), Commentf("ZEC should have minimum 1 confirmation for dust amounts"))

	// Test with small amount
	smallAmount := cosmos.NewUint(10000)
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, smallAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations >= 1, Equals, true, Commentf("ZEC should have minimum 1 confirmation, got %d", confirmations))
}

// TestQuoteInboundInfo_BTCMaxConfirmationRegression tests that BTC still respects MaxConfirmations-BTC
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_BTCMaxConfirmationRegression(c *C) {
	chain := common.BTCChain
	asset := common.BTCAsset
	amount := cosmos.NewUint(100000000 * common.One) // Very large amount

	// Set MaxConfirmations-BTC to 6
	s.k.SetMimir(s.ctx, "MaxConfirmations-BTC", 6)

	// Test with max confirmation set - should be capped at 6
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations <= 6, Equals, true, Commentf("BTC confirmations should be capped at MaxConfirmations-BTC value, got %d", confirmations))
}

// TestQuoteInboundInfo_ETHMaxConfirmationRegression tests that ETH still respects MaxConfirmations-ETH
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ETHMaxConfirmationRegression(c *C) {
	chain := common.ETHChain
	asset := common.ETHAsset

	// Create ETH pool for conversion
	poolETH := NewPool()
	poolETH.Asset = common.ETHAsset
	poolETH.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolETH.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolETH.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolETH.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolETH), IsNil)

	amount := cosmos.NewUint(10000 * common.One) // 10000 ETH

	// Set MaxConfirmations-ETH to 12
	s.k.SetMimir(s.ctx, "MaxConfirmations-ETH", 12)

	// Test with max confirmation set - should be capped at 12
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations <= 12, Equals, true, Commentf("ETH confirmations should be capped at MaxConfirmations-ETH value, got %d", confirmations))
}

// TestQuoteInboundInfo_ETHConfirmationFloorRegression tests that ETH still has floor of 2
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ETHConfirmationFloorRegression(c *C) {
	chain := common.ETHChain
	asset := common.ETHAsset

	// Create ETH pool for conversion
	poolETH := NewPool()
	poolETH.Asset = common.ETHAsset
	poolETH.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolETH.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolETH.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolETH.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolETH), IsNil)

	// Test with dust amount - should get minimum 2 confirmations
	dustAmount := cosmos.NewUint(1)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, dustAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, int64(2), Commentf("ETH should have minimum 2 confirmations for dust amounts"))
}

// TestQuoteInboundInfo_DASHConfirmationFloorRegression tests that DASH still has floor of 2
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_DASHConfirmationFloorRegression(c *C) {
	chain := common.DASHChain
	asset := common.DASHAsset

	// Test with dust amount - should get minimum 2 confirmations
	dustAmount := cosmos.NewUint(1)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, dustAmount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, int64(2), Commentf("DASH should have minimum 2 confirmations for dust amounts"))
}

// TestQuoteInboundInfo_BTCNoFloorRegression tests that BTC has no floor and can have 0 confirmations
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_BTCNoFloorRegression(c *C) {
	chain := common.BTCChain
	asset := common.BTCAsset

	// Test with dust amount - BTC has no floor, so it could be 0 or higher based on calculation
	dustAmount := cosmos.NewUint(1)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, dustAmount, chain, asset)
	c.Assert(err, IsNil)
	// Just verify no error - BTC can have 0 confirmations for dust
	c.Assert(confirmations >= 0, Equals, true, Commentf("BTC confirmations should be >= 0, got %d", confirmations))
}

// TestQuoteInboundInfo_ConfMultiplierRespected tests that ConfMultiplierBasisPoints mimir is respected
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_ConfMultiplierRespected(c *C) {
	chain := common.ZECChain
	asset := common.ZECAsset
	amount := cosmos.NewUint(1000000 * common.One)

	// Get baseline confirmations with default multiplier
	_, _, baselineConf, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)

	// Set a lower ConfMultiplierBasisPoints for ZEC (half the default)
	confMultiplierKey := fmt.Sprintf("ConfMultiplierBasisPoints-%s", chain.String())
	s.k.SetMimir(s.ctx, confMultiplierKey, int64(constants.MaxBasisPts/2))

	// Get confirmations with lower multiplier - should be roughly double
	_, _, lowerMultiplierConf, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)

	// With half the multiplier, we expect roughly double the confirmations
	// (accounting for rounding and floor)
	c.Assert(lowerMultiplierConf > baselineConf, Equals, true,
		Commentf("Lower multiplier should result in more confirmations: baseline=%d, lower=%d", baselineConf, lowerMultiplierConf))
}

// TestQuoteInboundInfo_NegativeMimirIgnored tests that negative mimir values are ignored
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_NegativeMimirIgnored(c *C) {
	chain := common.ZECChain
	asset := common.ZECAsset
	amount := cosmos.NewUint(1000000 * common.One)

	// Get baseline without mimir
	_, _, baseline, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)

	// Set negative MaxConfirmations-ZEC (should be ignored)
	s.k.SetMimir(s.ctx, "MaxConfirmations-ZEC", -1)

	// Should get same result as baseline (negative is ignored)
	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations, Equals, baseline, Commentf("Negative mimir should be ignored"))

	// Set negative ConfMultiplierBasisPoints (should be ignored, use default)
	confMultiplierKey := fmt.Sprintf("ConfMultiplierBasisPoints-%s", chain.String())
	s.k.SetMimir(s.ctx, confMultiplierKey, -1)

	// Should still work with default multiplier
	_, _, confirmations, err = quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(confirmations >= 1, Equals, true, Commentf("Should use default multiplier when mimir is negative"))
}

// TestQuoteInboundInfo_MaxCapBeforeFloor tests that floor is applied after max cap
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_MaxCapBeforeFloor(c *C) {
	chain := common.ZECChain
	asset := common.ZECAsset

	// Test with small amount and a very low max cap
	// This tests that when calculated confirmations would be low,
	// and max is also low, the floor still applies
	smallAmount := cosmos.NewUint(1000)

	// Calculate what confirmations would be without cap
	confMul := int64(constants.MaxBasisPts)
	confValue := common.GetUncappedShare(
		cosmos.NewUint(uint64(confMul)),
		cosmos.NewUint(constants.MaxBasisPts),
		cosmos.NewUint(uint64(chain.DefaultCoinbase())*common.One),
	)
	expectedConfUncapped := smallAmount.Quo(confValue).BigInt().Int64()
	if !smallAmount.Mod(confValue).IsZero() {
		expectedConfUncapped++
	}

	// If uncapped calculation gives us 0, floor should bring it to 1
	if expectedConfUncapped == 0 {
		_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, smallAmount, chain, asset)
		c.Assert(err, IsNil)
		c.Assert(confirmations, Equals, int64(1), Commentf("Floor of 1 should apply for dust amounts"))
	}

	// Now test that setting max=0 means "no max" (disabled)
	largeAmount := cosmos.NewUint(100000000 * common.One)
	s.k.SetMimir(s.ctx, "MaxConfirmations-ZEC", 0)

	_, _, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, largeAmount, chain, asset)
	c.Assert(err, IsNil)
	// With max=0 (disabled) and large amount, we get calculated value (respecting floor of 1)
	c.Assert(confirmations >= 1, Equals, true, Commentf("With max disabled, should get calculated confirmations >= floor"))
}

// TestQuoteInboundInfo_AddressAndRouter tests that address and router are returned correctly
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_AddressAndRouter(c *C) {
	// Test BTC (non-EVM chain)
	btcChain := common.BTCChain
	btcAsset := common.BTCAsset
	amount := cosmos.NewUint(100000000)

	address, router, _, err := quoteInboundInfo(s.ctx, s.mgr, amount, btcChain, btcAsset)
	c.Assert(err, IsNil)
	c.Assert(address.IsEmpty(), Equals, false, Commentf("BTC address should not be empty"))
	c.Assert(router.IsEmpty(), Equals, true, Commentf("BTC router should be empty (not EVM)"))

	// Test ETH (EVM chain) - need to set up router in vault
	ethChain := common.ETHChain
	ethAsset := common.ETHAsset

	// Get vault and add router
	vaults, err := s.k.GetAsgardVaultsByStatus(s.ctx, ActiveVault)
	c.Assert(err, IsNil)
	c.Assert(len(vaults) > 0, Equals, true)
	vault := vaults[0]
	vault.Routers = []ChainContract{
		{
			Chain:  ethChain,
			Router: GetRandomETHAddress(),
		},
	}
	c.Assert(s.k.SetVault(s.ctx, vault), IsNil)

	// Create ETH pool
	poolETH := NewPool()
	poolETH.Asset = common.ETHAsset
	poolETH.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolETH.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolETH.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolETH.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolETH), IsNil)

	address, router, _, err = quoteInboundInfo(s.ctx, s.mgr, amount, ethChain, ethAsset)
	c.Assert(err, IsNil)
	c.Assert(address.IsEmpty(), Equals, false, Commentf("ETH address should not be empty"))
	c.Assert(router.IsEmpty(), Equals, false, Commentf("ETH router should not be empty"))
}

// TestQuoteInboundInfo_BASEChainNoAddress tests that BASEChain returns no address
func (s *QuerierQuotesSuite) TestQuoteInboundInfo_BASEChainNoAddress(c *C) {
	chain := common.BASEChain
	asset := common.BaseAsset()
	amount := cosmos.NewUint(100000000)

	address, router, confirmations, err := quoteInboundInfo(s.ctx, s.mgr, amount, chain, asset)
	c.Assert(err, IsNil)
	c.Assert(address.Equals(common.NoAddress), Equals, true, Commentf("BASEChain should return NoAddress"))
	c.Assert(router.Equals(common.NoAddress), Equals, true, Commentf("BASEChain should return NoAddress for router"))
	c.Assert(confirmations, Equals, int64(0), Commentf("BASEChain should have 0 confirmations"))
}

func (s *QuerierQuotesSuite) TestQuoteSwapZecTransparentFromAddressMemoTooLong(c *C) {
	s.setupZecSwapContext(c)

	// Create ZEC pool
	poolZEC := NewPool()
	poolZEC.Asset = common.ZECAsset
	poolZEC.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolZEC.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolZEC.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolZEC.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolZEC), IsNil)

	q := url.Values{}
	q.Add(fromAssetParam, common.ZECAsset.String())
	q.Add(toAssetParam, common.BaseAsset().String())
	q.Add(amountParam, "1000000000")
	q.Add(destinationParam, "tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt")
	q.Add(refundAddressParam, "tmBPZXnxb9rDmvcoNwToVUbFotMVsrmt5YT")
	q.Add(intervalParam, "1")
	q.Add(quantityParam, "0")

	swapReq := abci.RequestQuery{Data: []byte("/mayachain/quote/swap?" + q.Encode())}
	res, err := queryQuoteSwap(s.ctx, swapReq, s.mgr)
	c.Assert(err, IsNil)

	var errorResp struct {
		Error string `json:"error"`
	}
	c.Assert(json.Unmarshal(res, &errorResp), IsNil)
	c.Assert(strings.Contains(errorResp.Error, "generated memo too long for source chain"), Equals, true)
}

func (s *QuerierQuotesSuite) TestQuoteSwapZecSaplingFromAddressMemoOk(c *C) {
	s.setupZecSwapContext(c)

	// Create ZEC pool
	poolZEC := NewPool()
	poolZEC.Asset = common.ZECAsset
	poolZEC.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolZEC.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolZEC.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolZEC.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolZEC), IsNil)

	q := url.Values{}
	q.Add(fromAssetParam, common.ZECAsset.String())
	q.Add(toAssetParam, common.BaseAsset().String())
	q.Add(amountParam, "100000000000")
	q.Add(destinationParam, "tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt")
	q.Add(refundAddressParam, "tmBPZXnxb9rDmvcoNwToVUbFotMVsrmt5YT")
	q.Add(intervalParam, "1")
	q.Add(quantityParam, "0")
	q.Add(fromAddressParam, "zregtestsapling18wz9q62v2t872a0dt70xtrfrk06hpa8a8kgej4hs7xsazk86u9er3xlkzkkmc9llx2zvz85l232")

	swapReq := abci.RequestQuery{Data: []byte("/mayachain/quote/swap?" + q.Encode())}
	res, err := queryQuoteSwap(s.ctx, swapReq, s.mgr)
	c.Assert(err, IsNil)

	var qsr openapi.QuoteSwapResponse
	c.Assert(json.Unmarshal(res, &qsr), IsNil)
	c.Assert(qsr.Memo, NotNil)
	c.Assert(*qsr.Memo, Equals, "=:c:tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt/tmBPZXnxb9rDmvcoNwToVUbFotMVsrmt5YT:0/1/0")
}

func (s *QuerierQuotesSuite) TestQuoteSwapZecUnifiedFromAddressMemoOk(c *C) {
	s.setupZecSwapContext(c)

	// Create ZEC pool
	poolZEC := NewPool()
	poolZEC.Asset = common.ZECAsset
	poolZEC.BalanceAsset = cosmos.NewUint(1000000 * common.One)
	poolZEC.BalanceCacao = cosmos.NewUint(100000000 * common.One)
	poolZEC.LPUnits = cosmos.NewUint(1000000 * common.One)
	poolZEC.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolZEC), IsNil)

	q := url.Values{}
	q.Add(fromAssetParam, common.ZECAsset.String())
	q.Add(toAssetParam, common.BaseAsset().String())
	q.Add(amountParam, "10000000000")
	q.Add(destinationParam, "tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt")
	q.Add(refundAddressParam, "tmBPZXnxb9rDmvcoNwToVUbFotMVsrmt5YT")
	q.Add(intervalParam, "1")
	q.Add(quantityParam, "0")
	q.Add(fromAddressParam, "u1k399t95pnvkz46tz632mgfyr38ncs97h7g8cdp6e06ktzasqam7g7n96n3yw4ytva6gepkzjpnph7e8r658vvzqcadhw2lm5x57p0yw4")

	swapReq := abci.RequestQuery{Data: []byte("/mayachain/quote/swap?" + q.Encode())}
	res, err := queryQuoteSwap(s.ctx, swapReq, s.mgr)
	c.Assert(err, IsNil)

	var qsr openapi.QuoteSwapResponse
	c.Assert(json.Unmarshal(res, &qsr), IsNil)
	c.Assert(qsr.Memo, NotNil)
	c.Assert(*qsr.Memo, Equals, "=:c:tmaya1zf3gsk7edzwl9syyefvfhle37cjtql35hdgtzt/tmBPZXnxb9rDmvcoNwToVUbFotMVsrmt5YT:0/1/0")
}

func (s *QuerierQuotesSuite) TestQuoteSwapToZecUnifiedFromMayaMemoOk(c *C) {
	s.setupZecSwapContext(c)

	// Create ZEC pool
	poolZEC := NewPool()
	poolZEC.Asset = common.ZECAsset
	poolZEC.BalanceAsset = cosmos.NewUint(100000000 * common.One)
	poolZEC.BalanceCacao = cosmos.NewUint(10000000000 * common.One)
	poolZEC.LPUnits = cosmos.NewUint(100000000 * common.One)
	poolZEC.Status = PoolAvailable
	c.Assert(s.k.SetPool(s.ctx, poolZEC), IsNil)

	q := url.Values{}
	q.Add(fromAssetParam, common.BaseAsset().String())
	q.Add(toAssetParam, common.ZECAsset.String())
	q.Add(amountParam, "50000000")
	q.Add(destinationParam, "uregtest177ng78krqe8mz8qhme9lj6jndp58m6z459ve4w08gekk5098y4yeskaghjgt9ruz6da60875z0hr4k8cftdszhqgxyzwmuse9rqn2f540rnch6ud93lzt5nqv74evamnry726exlyle7wfjwy3ucf4t0tz85vgrpv276sjh5lj7r79qjjd7a8fxrh3s2cpejj8l2m26mr3v7xdy2e04")

	swapReq := abci.RequestQuery{Data: []byte("/mayachain/quote/swap?" + q.Encode())}
	res, err := queryQuoteSwap(s.ctx, swapReq, s.mgr)
	c.Assert(err, IsNil)

	var qsr openapi.QuoteSwapResponse
	c.Assert(json.Unmarshal(res, &qsr), IsNil)
	c.Assert(qsr.Memo, NotNil)
	c.Assert(*qsr.Memo, Equals, "=:ZEC.ZEC:uregtest177ng78krqe8mz8qhme9lj6jndp58m6z459ve4w08gekk5098y4yeskaghjgt9ruz6da60875z0hr4k8cftdszhqgxyzwmuse9rqn2f540rnch6ud93lzt5nqv74evamnry726exlyle7wfjwy3ucf4t0tz85vgrpv276sjh5lj7r79qjjd7a8fxrh3s2cpejj8l2m26mr3v7xdy2e04")
}
