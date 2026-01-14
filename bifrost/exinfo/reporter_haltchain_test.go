package exinfo

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"strings"
	"sync"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient/types"
	btypes "gitlab.com/mayachain/mayanode/bifrost/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/config"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain"
	ctypes "gitlab.com/mayachain/mayanode/x/mayachain/types"
	. "gopkg.in/check.v1"
)

type HaltChainSuite struct{}

var _ = Suite(&HaltChainSuite{})

// mockChainClient is a mock that satisfies the chainclients.ChainClient interface
type mockChainClient struct {
	chain                 common.Chain
	cfg                   config.BifrostChainConfiguration
	gas                   cosmos.Uint
	account               common.Account
	accounts              map[string]common.Account
	err                   error
	blockScannerHeight    int64
	blockScannerIsHealthy bool
	chainHeight           int64
}

func (m *mockChainClient) GetChain() common.Chain                      { return m.chain }
func (m *mockChainClient) GetConfig() config.BifrostChainConfiguration { return m.cfg }
func (m *mockChainClient) GetCurrentGas() cosmos.Uint                  { return m.gas }
func (m *mockChainClient) GetAccount(pk common.PubKey, height *big.Int) (common.Account, error) {
	if m.accounts != nil {
		if acct, ok := m.accounts[pk.String()]; ok {
			return acct, m.err
		}
	}
	return m.account, m.err
}
func (m *mockChainClient) GetBlockScannerHeight() (int64, error) { return m.blockScannerHeight, nil }
func (m *mockChainClient) IsBlockScannerHealthy() bool           { return m.blockScannerIsHealthy }
func (m *mockChainClient) Start(globalTxsQueue chan types.TxIn, globalErrataQueue chan types.ErrataBlock, globalSolvencyQueue chan types.Solvency, exInfoDispatcher btypes.ExInfoDispatcher) {
}
func (m *mockChainClient) Stop()                                                 {}
func (m *mockChainClient) GetHeight() (int64, error)                             { return m.chainHeight, nil }
func (m *mockChainClient) OnObservedTxIn(txIn types.TxInItem, blockHeight int64) {}
func (m *mockChainClient) GetAccountByAddress(address string, _ *big.Int) (common.Account, error) {
	return m.account, nil
}
func (b *mockChainClient) ConfirmationCountReady(txIn types.TxIn) bool { return true }
func (b *mockChainClient) GetConfirmationCount(txIn types.TxIn) int64  { return 0 }
func (b *mockChainClient) GetLatestTxForVault(vault string) (string, string, error) {
	return "", "", nil
}

func (b *mockChainClient) SignTx(tx types.TxOutItem, height int64) ([]byte, []byte, *types.TxInItem, error) {
	return nil, nil, nil, nil
}

func (b *mockChainClient) BroadcastTx(_ types.TxOutItem, _ []byte) (string, error) { return "", nil }

func (m *mockChainClient) GetAddress(poolPubKey common.PubKey) string {
	addr, _ := mayachain.GetRandomPubKey().GetAddress(m.chain)
	return addr.String()
}

func (m *mockChainClient) GetGasEstimateForSolvency() cosmos.Uint {
	return m.gas
}

type mimirMap struct {
	mimir map[string]int64
	mu    sync.Mutex
}

func (mm *mimirMap) set(key string, value int64) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	if mm.mimir == nil {
		mm.mimir = map[string]int64{}
	}
	lowerKey := strings.ToUpper(key)
	mm.mimir[lowerKey] = value
}

func (mm *mimirMap) lookup(key string) (int64, bool) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	lowerKey := strings.ToUpper(key)
	value, ok := mm.mimir[lowerKey]
	return value, ok
}

func (mm *mimirMap) get(key string) int64 {
	value, ok := mm.lookup(key)
	if !ok {
		return -1
	}
	return value
}

func (mm *mimirMap) items() map[string]int64 {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	copyMimir := make(map[string]int64, len(mm.mimir))
	maps.Copy(copyMimir, mm.mimir)
	return copyMimir
}

func (mm *mimirMap) clear() {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.mimir = map[string]int64{}
}

func (mm *mimirMap) setFull(full map[string]int64) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.mimir = map[string]int64{}
	for k, v := range full {
		mm.mimir[strings.ToUpper(k)] = v
	}
}

// mockMayachainBridge is a mock for the bridge
type mayaMockBridge struct {
	mayaclient.MayachainBridge
	getAsgardsFunc func() (ctypes.Vaults, error)
	msgs           []ctypes.MsgExInfo
	mimir          mimirMap
	mu             sync.Mutex
}

func (m *mayaMockBridge) GetAsgards() (ctypes.Vaults, error) {
	return m.getAsgardsFunc()
}

func (m *mayaMockBridge) FetchNodeStatus() (ctypes.NodeStatus, error) {
	return ctypes.NodeStatus_Active, nil
}

func (b *mayaMockBridge) GetExInfoMsg(exInfo ctypes.ExInfo) sdk.Msg {
	addr := ctypes.GetRandomBaseAddress()
	signer, _ := addr.AccAddress()
	msg, _ := ctypes.NewMsgExInfo(exInfo, signer)
	return msg
}

func (b *mayaMockBridge) Broadcast(msgs ...sdk.Msg) (common.TxID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	msg, _ := msgs[0].(*ctypes.MsgExInfo)
	if b.msgs == nil {
		b.msgs = []ctypes.MsgExInfo{*msg}
	} else {
		for _, m := range b.msgs {
			if msg.ReasonId == m.ReasonId && msg.Height == m.Height && msg.Chain == m.Chain && msg.Data == m.Data {
				// tx already signed - ignore
				return "", nil
			}
		}
		b.msgs = append(b.msgs, *msg)
	}
	return "0x123", nil
}

func (b *mayaMockBridge) GetMimir(key string) (int64, error) {
	return b.mimir.get(key), nil
}

func (b *mayaMockBridge) GetMimirWithRef(template, ref string) (int64, error) {
	key := fmt.Sprintf(template, ref)
	return b.GetMimir(key)
}

func (b *mayaMockBridge) getMsgs() []ctypes.MsgExInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	copyMsgs := b.msgs
	b.msgs = nil
	return copyMsgs
}

type mockTCChainClient struct {
	mockChainClient
	mimir mimirMap
}

type mayaMockBridgeWithHandler struct {
	mayaMockBridge
}

func (b *mayaMockBridgeWithHandler) GetBlockHeight() (int64, error) {
	return 69, nil
}

func (tc *mockTCChainClient) GetTHORChainMimir() (map[string]int64, error) {
	return tc.mimir.items(), nil
}

// mimic the ExInfo handler in Mayanode
func (b *mayaMockBridgeWithHandler) handleMsgs(c *C) []ctypes.MsgExInfo {
	allMsgs := b.getMsgs()
	msgs := []ctypes.MsgExInfo{}
	for _, msg := range allMsgs {
		// ignore other ReasonIds (eg solvency)
		if msg.ReasonId != ctypes.HaltChainExInfoReasonId {
			continue
		}
		msgs = append(msgs, msg)
		haltExInfo := ctypes.ExInfoHaltChain{}
		c.Assert(json.Unmarshal([]byte(msg.Data), &haltExInfo), IsNil)
		var mimirHaltKey string
		if msg.Chain.Equals(common.THORChain) {
			mimirHaltKey = "HaltTHORChain"
		} else {
			mimirHaltKey = fmt.Sprintf("Halt%sChainAgg", msg.Chain)
		}
		mimirHalt := b.mimir.get(mimirHaltKey)
		if mimirHalt == 1 || (mimirHalt > 1) == haltExInfo.Halt {
			// THORChain halted manually or halt already set to desired state
			return msgs
		}
		var err error
		newMimirValue := int64(0)
		if haltExInfo.Halt {
			newMimirValue, err = b.GetBlockHeight()
			c.Assert(err, IsNil)
		}
		b.mimir.set(mimirHaltKey, newMimirValue)
	}
	return msgs
}

func resetMimir(maya *mayaMockBridgeWithHandler, tc *mockTCChainClient) {
	maya.mimir.clear()
	maya.mimir.set("HaltTHORChain", 0)
	tc.mimir.clear()
}

func (s *HaltChainSuite) SetUpSuite(c *C) {
	ctypes.SetupConfigForTest()
}

func (s *HaltChainSuite) TestHalChain(c *C) {
	// speed up Mayachain for quick tests
	constants.MayachainBlockTime = 100 * time.Millisecond

	halt := true
	unhalt := false
	client := &mockTCChainClient{}
	client.chain = common.THORChain
	client.chainHeight = 99
	client.blockScannerHeight = 98
	client.gas = cosmos.NewUint(10)
	chains := map[common.Chain]ChainClient{client.chain: client}
	testCases := []struct {
		name               string
		tcMimir, mayaMimir map[string]int64
		expectReport       bool
		expectedHeight     int64
		expectedChain      common.Chain
		expectedHaltValue  bool
		expectedError      string
		expectedMayaMimir  map[string]int64
	}{
		{
			name:              "1. TC HaltChainGlobal = 50 -> should halt -> MC HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltChainGlobal": 50}, // halted in the past
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:              "2. TC HaltChainGlobal = 0, MC HaltTHORChain = 50 -> should un-halt -> MC HaltTHORChain = 0",
			mayaMimir:         map[string]int64{"HaltTHORChain": 50},
			expectReport:      true,
			expectedHaltValue: unhalt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 0},
		},
		{
			name:         "3. TC NodePauseChainGlobal = 50 - in the past -> should not send exinfo",
			tcMimir:      map[string]int64{"NodePauseChainGlobal": 50}, // halted in the past
			expectReport: false,
		},
		{
			name:              "4. TC NodePauseChainGlobal = 100 - in the future -> should halt -> MC HaltTHORChain = 69",
			tcMimir:           map[string]int64{"NodePauseChainGlobal": 100}, // halt in the future
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:              "5. TC HaltChainGlobal -> should halt -> MC HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltChainGlobal": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:              "6. TC HaltTrading -> should halt -> MC HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltTrading": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:              "7. TC HaltTHORChain -> should halt -> MC HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltTHORChain": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:              "8. TC HaltAvaxChain -> should set -> HaltAvaxChainAgg = 69", // Halt<chain>Chain, Halt<chain>Trading, SolvencyHalt<chain>Chain
			tcMimir:           map[string]int64{"HaltAvaxChain": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.AVAXChain,
			expectedMayaMimir: map[string]int64{"HaltAvaxChainAgg": 69},
		},
		{
			name:              "9. TC HaltBCHTrading -> should set -> HaltAvaxChainAgg = 69", // Halt<chain>Chain, Halt<chain>Trading, SolvencyHalt<chain>Chain
			tcMimir:           map[string]int64{"HaltBCHTrading": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.Chain("BCH"),
			expectedMayaMimir: map[string]int64{"HaltBCHChainAgg": 69},
		},
		{
			name:              "10. TC SolvencyHaltBSCChain -> should set -> HaltAvaxChainAgg = 69", // Halt<chain>Chain, Halt<chain>Trading, SolvencyHalt<chain>Chain
			tcMimir:           map[string]int64{"SolvencyHaltBSCChain": 1},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.Chain("BSC"),
			expectedMayaMimir: map[string]int64{"HaltBSCChainAgg": 69},
		},
		{
			name:              "11. TC multiple halts -> should halt -> HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltChainGlobal": 50, "HaltTrading": 51, "HaltTHORChain": 52, "NodePauseChainGlobal": 53},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 69},
		},
		{
			name:         "12. TC multiple halts -> should do nothing -> HaltTHORChain = 69",
			tcMimir:      map[string]int64{"HaltChainGlobal": 50, "HaltTrading": 0, "HaltTHORChain": 0, "NodePauseChainGlobal": 53},
			mayaMimir:    map[string]int64{"HaltTHORChain": 69},
			expectReport: false,
		},
		{
			name:              "13. TC multiple halts -> should un-halt -> HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltChainGlobal": 0, "HaltTrading": 0, "HaltTHORChain": 0, "NodePauseChainGlobal": 53},
			mayaMimir:         map[string]int64{"HaltTHORChain": 69},
			expectReport:      true,
			expectedHaltValue: unhalt,
			expectedChain:     common.THORChain,
			expectedMayaMimir: map[string]int64{"HaltTHORChain": 0},
		},
		{
			name:              "14. TC multiple AVAX halts -> should halt AVAX -> HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltAvaxChain": 50, "HaltAvaxTrading": 51, "SolvencyHaltAvaxChain": 52},
			expectReport:      true,
			expectedHaltValue: halt,
			expectedChain:     common.AVAXChain,
			expectedMayaMimir: map[string]int64{"HaltAvaxChainAgg": 69},
		},
		{
			name:         "15. TC multiple AVAX halts -> should halt AVAX -> HaltTHORChain = 69",
			tcMimir:      map[string]int64{"HaltAvaxChain": 0, "HaltAvaxTrading": 0, "SolvencyHaltAvaxChain": 52},
			mayaMimir:    map[string]int64{"HaltAvaxChainAgg": 69},
			expectReport: false,
		},
		{
			name:              "16. TC multiple AVAX halts -> should halt AVAX -> HaltTHORChain = 69",
			tcMimir:           map[string]int64{"HaltAvaxChain": 0, "HaltAvaxTrading": 0, "SolvencyHaltAvaxChain": 0},
			mayaMimir:         map[string]int64{"HaltAvaxChainAgg": 69},
			expectReport:      true,
			expectedHaltValue: unhalt,
			expectedChain:     common.AVAXChain,
			expectedMayaMimir: map[string]int64{"HaltAvaxChainAgg": 0},
		},
	}

	asgards := ctypes.Vaults{ctypes.Vault{PubKey: ctypes.GetRandomPubKey()}}
	finishedCnt := 0
	for _, tc := range testCases {
		c.Log(fmt.Sprintf("Test: %s", tc.name))
		fmt.Printf("Test: %s\n", tc.name)
		mockBridge := &mayaMockBridgeWithHandler{}
		mockBridge.getAsgardsFunc = func() (ctypes.Vaults, error) {
			return asgards, nil
		}
		// set up the initial environment
		resetMimir(mockBridge, client)
		mockBridge.mimir.setFull(tc.mayaMimir)
		client.mimir.setFull(tc.tcMimir)

		// helper functions
		verifyReport := func(height int64, chain common.Chain, reasonId int64, data string) {
			exHaltChain := ctypes.ExInfoHaltChain{}
			c.Assert(json.Unmarshal([]byte(data), &exHaltChain), IsNil)
			c.Assert(int(reasonId), Equals, int(ctypes.HaltChainExInfoReasonId))
			c.Assert(height, Equals, tc.expectedHeight)
			c.Assert(chain, Equals, tc.expectedChain)
			c.Assert(exHaltChain.Halt, Equals, tc.expectedHaltValue)
		}
		verifyCollected := func(allExInfo []ctypes.ExInfo) {
			if tc.expectReport {
				c.Assert(allExInfo, HasLen, 1)
				ex := allExInfo[0]
				verifyReport(ex.Height, ex.Chain, ex.ReasonId, ex.Data)
			} else {
				c.Assert(allExInfo, HasLen, 0)
			}
		}
		verifyMimir := func() {
			for key, expVal := range tc.expectedMayaMimir {
				resVal := mockBridge.mimir.get(key)
				c.Assert(resVal, Equals, expVal)
			}
		}
		verifyResults := func(expectReport bool) {
			// wait for message to arrive
			for range 20 {
				time.Sleep(constants.MayachainBlockTime / 15)
				if mockBridge.msgs != nil {
					break
				}
			}
			// simulate message handling in mayanode
			msgs := mockBridge.handleMsgs(c)
			if expectReport {
				c.Assert(msgs, HasLen, 1)
				msg := msgs[0]
				verifyReport(msg.Height, msg.Chain, msg.ReasonId, msg.Data)
				verifyMimir()
			} else {
				c.Assert(msgs, HasLen, 0)
			}
		}

		// create reporter
		reporter := newHaltChainReporter(client, mockBridge)

		// test Collect
		allExInfo, err := reporter.Collect(fromBlockScanner)
		if tc.expectedError != "" {
			c.Assert(err, NotNil)
			c.Assert(err.Error(), Equals, tc.expectedError)
		} else {
			c.Assert(err, IsNil)
		}

		// verify Collect results
		tc.expectedHeight = client.blockScannerHeight
		verifyCollected(allExInfo)

		// test full ExInfo Dispatcher (with running halt_chain runner)
		func() {
			stopper := make(chan struct{})
			wg := sync.WaitGroup{}
			defer func() {
				close(stopper)
				wg.Wait()
			}()

			// set up the initial environment
			resetMimir(mockBridge, client)
			mockBridge.mimir.setFull(tc.mayaMimir)
			client.mimir.setFull(tc.tcMimir)

			// prepare dispatcher
			dispatcher := NewDispatcher(chains, mockBridge, nil, stopper, &wg)

			// now trigger exinfo checks
			// if TC is halted on Maya, runner will trigger exinfo, otherwise we simulate triggering from block scanner
			if mockBridge.mimir.get("HaltTHORChain") <= 0 {
				dispatcher.Process(client.chain, 0) // 0 - let the dispatcher fetch the blockscanner height
				// bockscanner sends fetch height
				tc.expectedHeight = client.blockScannerHeight
			} else {
				// runner sends the real chain height
				tc.expectedHeight = client.chainHeight
			}

			// verify processed message results (maya mimir values)
			verifyResults(tc.expectReport)

			if tc.expectedHaltValue == halt && tc.expectedChain.Equals(common.THORChain) {
				// now try to unhalt
				// runner should be active now (TC halted on Maya)
				client.mimir.setFull(nil) // clear all TC mimirs
				// runner should unhalt
				tc.expectReport = true
				tc.expectedHaltValue = unhalt
				tc.expectedMayaMimir = map[string]int64{"HaltTHORChain": 0}
				tc.expectedHeight = client.chainHeight
				verifyResults(tc.expectReport)
			}
		}()
		finishedCnt++
	}
	fmt.Printf("Halt Chain ExInfo Tests Finished: %d / %d\n", finishedCnt, len(testCases))
}
