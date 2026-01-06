package runners

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/hd"
	ckeys "github.com/cosmos/cosmos-sdk/crypto/keyring"
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/bifrost/metrics"
	"gitlab.com/mayachain/mayanode/cmd"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/config"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

func TestPackage(t *testing.T) { TestingT(t) }

type SolvencyTestSuite struct {
	sp   *DummySolvencyCheckProvider
	m    *metrics.Metrics
	cfg  config.BifrostClientConfiguration
	keys *mayaclient.Keys
}

var _ = Suite(&SolvencyTestSuite{})

func (s *SolvencyTestSuite) SetUpSuite(c *C) {
	sp := &DummySolvencyCheckProvider{}
	s.sp = sp

	m, _ := metrics.NewMetrics(config.BifrostMetricsConfiguration{
		Enabled:      false,
		ListenPort:   9090,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
		Chains:       common.Chains{common.BNBChain},
	})
	s.m = m

	cfg := config.BifrostClientConfiguration{
		ChainID:         "thorchain",
		ChainHost:       "localhost",
		SignerName:      "bob",
		SignerPasswd:    "password",
		ChainHomeFolder: ".",
	}
	kb := ckeys.NewInMemory()
	_, _, err := kb.NewMnemonic(cfg.SignerName, ckeys.English, cmd.BASEChainHDPath, cfg.SignerPasswd, hd.Secp256k1)
	c.Assert(err, IsNil)
	s.cfg = cfg
	s.keys = mayaclient.NewKeysWithKeybase(kb, cfg.SignerName, cfg.SignerPasswd)

	c.Assert(err, IsNil)
}

func (s *SolvencyTestSuite) TestSolvencyCheck(c *C) {
	mimirMap := map[string]int{
		"HaltBNBChain":         0,
		"SolvencyHaltBNBChain": 0,
	}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.Logf("================>:%s", r.RequestURI)
		if strings.HasPrefix(r.RequestURI, mayaclient.MimirEndpoint) {
			parts := strings.Split(r.RequestURI, "/key/")
			mimirKey := parts[1]

			mimirValue := 0
			if val, found := mimirMap[mimirKey]; found {
				mimirValue = val
			}

			if _, err := w.Write([]byte(strconv.Itoa(mimirValue))); err != nil {
				c.Error(err)
			}
		}
	})

	server := httptest.NewServer(h)
	defer server.Close()
	bridge, _ := mayaclient.NewMayachainBridge(config.BifrostClientConfiguration{
		ChainID:         "thorchain",
		ChainHost:       server.Listener.Addr().String(),
		ChainRPC:        server.Listener.Addr().String(),
		SignerName:      "bob",
		SignerPasswd:    "password",
		ChainHomeFolder: ".",
	}, s.m, s.keys)

	stopchan := make(chan struct{})
	wg := &sync.WaitGroup{}

	originalBlockTime := constants.MayachainBlockTime
	defer func() { constants.MayachainBlockTime = originalBlockTime }()
	constants.MayachainBlockTime = 1 * time.Second

	// waitForSolvencyCheck polls for test condition or times out
	waitForSolvencyCheck := func(shouldHaveRun bool, maxWait time.Duration) {
		deadline := time.Now().Add(maxWait)
		for time.Now().Before(deadline) {
			if s.sp.ShouldReportSolvencyRan == shouldHaveRun && s.sp.ReportSolvencyRun == shouldHaveRun {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// Happy path, shouldn't check solvency if nothing halted (chain clients will report solvency)
	s.sp.ResetChecks()
	wg.Add(1)
	go SolvencyCheckRunner(common.BNBChain, s.sp, bridge, stopchan, wg, constants.MayachainBlockTime)
	waitForSolvencyCheck(false, 2*time.Second)

	c.Assert(s.sp.ShouldReportSolvencyRan, Equals, false)
	c.Assert(s.sp.ReportSolvencyRun, Equals, false)

	// Admin halted, still don't check solvency
	mimirMap["HaltBNBChain"] = 1
	s.sp.ResetChecks()
	wg.Add(1)
	go SolvencyCheckRunner(common.BNBChain, s.sp, bridge, stopchan, wg, constants.MayachainBlockTime)
	waitForSolvencyCheck(false, 2*time.Second)

	c.Assert(s.sp.ShouldReportSolvencyRan, Equals, false)
	c.Assert(s.sp.ReportSolvencyRun, Equals, false)

	// Double-spend check halted chain client, check solvency here
	mimirMap["HaltBNBChain"] = 10
	s.sp.ResetChecks()
	wg.Add(1)
	go SolvencyCheckRunner(common.BNBChain, s.sp, bridge, stopchan, wg, constants.MayachainBlockTime)
	waitForSolvencyCheck(true, 2*time.Second)

	c.Assert(s.sp.ShouldReportSolvencyRan, Equals, true)
	c.Assert(s.sp.ReportSolvencyRun, Equals, true)
	mimirMap["HaltBNBChain"] = 0

	// Solvency halted chain, need to report solvency here as chain client is paused
	mimirMap["SolvencyHaltBNBChain"] = 1
	s.sp.ResetChecks()
	wg.Add(1)
	go SolvencyCheckRunner(common.BNBChain, s.sp, bridge, stopchan, wg, constants.MayachainBlockTime)
	waitForSolvencyCheck(true, 2*time.Second)

	c.Assert(s.sp.ShouldReportSolvencyRan, Equals, true)
	c.Assert(s.sp.ReportSolvencyRun, Equals, true)
}

// Mock SolvencyCheckProvider
type DummySolvencyCheckProvider struct {
	ShouldReportSolvencyRan bool
	ReportSolvencyRun       bool
}

func (d *DummySolvencyCheckProvider) ResetChecks() {
	d.ShouldReportSolvencyRan = false
	d.ReportSolvencyRun = false
}

func (d *DummySolvencyCheckProvider) GetHeight() (int64, error) {
	return 0, nil
}

func (d *DummySolvencyCheckProvider) ShouldReportSolvency(height int64) bool {
	d.ShouldReportSolvencyRan = true
	return true
}

func (d *DummySolvencyCheckProvider) ReportSolvency(height int64) error {
	d.ReportSolvencyRun = true
	return nil
}

func (s *SolvencyTestSuite) TestIsVaultSolvent(c *C) {
	mkVault := func(coins ...common.Coin) types.Vault {
		return types.Vault{
			BlockHeight: 1,
			PubKey:      types.GetRandomPubKey(),
			Coins:       common.NewCoins(coins...),
			Type:        types.VaultType_AsgardVault,
			Status:      types.VaultStatus_ActiveVault,
		}
	}

	ethVaultAmount := cosmos.NewUint(102400000000)
	ethSlightlyShort := cosmos.NewUint(102305000000)
	ethTooShort := cosmos.NewUint(102205000000)
	gasAllowanceFee := cosmos.NewUint(80000 * 120)

	testCases := []struct {
		name          string
		chain         common.Chain
		accountCoins  common.Coins
		vaultCoins    []common.Coin
		currentGasFee cosmos.Uint
		expected      bool
	}{
		{
			name:          "wallet matches vault expectations",
			chain:         common.ETHChain,
			accountCoins:  common.NewCoins(common.NewCoin(common.ETHAsset, ethVaultAmount)),
			vaultCoins:    []common.Coin{common.NewCoin(common.ETHAsset, ethVaultAmount)},
			currentGasFee: cosmos.ZeroUint(),
			expected:      true,
		},
		{
			name:          "gas asset gap below allowance remains solvent",
			chain:         common.ETHChain,
			accountCoins:  common.NewCoins(common.NewCoin(common.ETHAsset, ethSlightlyShort)),
			vaultCoins:    []common.Coin{common.NewCoin(common.ETHAsset, ethVaultAmount)},
			currentGasFee: gasAllowanceFee,
			expected:      true,
		},
		{
			name:          "gas asset gap above allowance flags insolvency",
			chain:         common.ETHChain,
			accountCoins:  common.NewCoins(common.NewCoin(common.ETHAsset, ethTooShort)),
			vaultCoins:    []common.Coin{common.NewCoin(common.ETHAsset, ethVaultAmount)},
			currentGasFee: gasAllowanceFee,
			expected:      false,
		},
		{
			name:          "missing non gas asset flags insolvency",
			chain:         common.ETHChain,
			accountCoins:  common.NewCoins(),
			vaultCoins:    []common.Coin{common.NewCoin(common.USDTAsset, cosmos.NewUint(250))},
			currentGasFee: cosmos.ZeroUint(),
			expected:      false,
		},
		{
			name:         "missing gas asset within allowance remains solvent",
			chain:        common.BTCChain,
			accountCoins: common.NewCoins(),
			vaultCoins: []common.Coin{
				common.NewCoin(common.BTCAsset, cosmos.NewUint(90)),
			},
			currentGasFee: cosmos.NewUint(10),
			expected:      true,
		},
		{
			name:         "missing gas asset at allowance threshold flags insolvency",
			chain:        common.BTCChain,
			accountCoins: common.NewCoins(),
			vaultCoins: []common.Coin{
				common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
			},
			currentGasFee: cosmos.NewUint(10),
			expected:      false,
		},
		{
			name:  "extra wallet asset ignored when vault assets satisfied",
			chain: common.ETHChain,
			accountCoins: common.NewCoins(
				common.NewCoin(common.ETHAsset, ethVaultAmount),
				common.NewCoin(common.BTCAsset, cosmos.NewUint(42)),
			),
			vaultCoins: []common.Coin{
				common.NewCoin(common.ETHAsset, ethVaultAmount),
			},
			currentGasFee: cosmos.ZeroUint(),
			expected:      true,
		},
		{
			name:  "assets from other chains are ignored",
			chain: common.ZECChain,
			accountCoins: common.NewCoins(
				common.NewCoin(common.ZECAsset, cosmos.NewUint(50)),
			),
			vaultCoins: []common.Coin{
				common.NewCoin(common.ZECAsset, cosmos.NewUint(50)),
				common.NewCoin(common.BTCAsset, cosmos.NewUint(100)),
			},
			currentGasFee: cosmos.ZeroUint(),
			expected:      true,
		},
	}

	for _, tc := range testCases {
		vault := mkVault(tc.vaultCoins...)
		account := common.Account{
			Coins: tc.accountCoins,
		}
		c.Assert(IsVaultSolvent(tc.chain, account, vault, tc.currentGasFee), Equals, tc.expected, Commentf(tc.name))
	}
}
