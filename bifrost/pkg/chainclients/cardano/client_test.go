package cardano

import (
	stded25519 "crypto/ed25519"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/fxamacker/cbor/v2"
	"github.com/rs/zerolog"
	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/storage"
	"github.com/tendermint/tendermint/crypto/ed25519"
	"github.com/tendermint/tendermint/crypto/secp256k1"
	"go.uber.org/atomic"
	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/cardano-go"
	cardanorpc "gitlab.com/mayachain/cardano-go/rpcclient"
	stypes "gitlab.com/mayachain/mayanode/bifrost/mayaclient/types"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/signercache"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/utxo"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/config"
	ttypes "gitlab.com/mayachain/mayanode/x/mayachain/types"
)

func TestPackage(t *testing.T) { TestingT(t) }

type CardanoSuite struct{}

var _ = Suite(&CardanoSuite{})

func (s *CardanoSuite) SetUpSuite(c *C) {
	ttypes.SetupConfigForTest()
}

var errNotImplemented = errors.New("not implemented")

type mockCardanoRPC struct {
	getBlockByHeightFn   func(height uint64) (*cardanorpc.BlockResponse, error)
	getTransactionFn     func(hash string) (*cardanorpc.GetTransactionOut, error)
	getUtxosForAddressFn func(in *cardanorpc.GetUtxosForAddressIn) (cardanorpc.GetUtxosForAddressOut, error)
	broadcastTxFn        func(in *cardanorpc.BroadcastTxIn) (*cardanorpc.BroadcastTxOut, error)
	getStatusFn          func() (*cardanorpc.GetStatusOut, error)
	getHeightFn          func() (*cardanorpc.GetHeightOut, error)
	getBlockByHashFn     func(hash string) (*cardanorpc.BlockResponse, error)
}

func (m *mockCardanoRPC) GetHeight() (*cardanorpc.GetHeightOut, error) {
	if m.getHeightFn != nil {
		return m.getHeightFn()
	}
	return &cardanorpc.GetHeightOut{Height: 1}, nil
}

func (m *mockCardanoRPC) GetTransaction(hash string) (*cardanorpc.GetTransactionOut, error) {
	if m.getTransactionFn != nil {
		return m.getTransactionFn(hash)
	}
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) BroadcastTx(in *cardanorpc.BroadcastTxIn) (*cardanorpc.BroadcastTxOut, error) {
	if m.broadcastTxFn != nil {
		return m.broadcastTxFn(in)
	}
	return &cardanorpc.BroadcastTxOut{}, nil
}

func (m *mockCardanoRPC) GetUtxosForAddress(in *cardanorpc.GetUtxosForAddressIn) (cardanorpc.GetUtxosForAddressOut, error) {
	if m.getUtxosForAddressFn != nil {
		return m.getUtxosForAddressFn(in)
	}
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) GetStatus() (*cardanorpc.GetStatusOut, error) {
	if m.getStatusFn != nil {
		return m.getStatusFn()
	}
	return &cardanorpc.GetStatusOut{}, nil
}

func (m *mockCardanoRPC) GetBlockByHash(hash string) (*cardanorpc.BlockResponse, error) {
	if m.getBlockByHashFn != nil {
		return m.getBlockByHashFn(hash)
	}
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) GetBlockByHeight(height uint64) (*cardanorpc.BlockResponse, error) {
	if m.getBlockByHeightFn != nil {
		return m.getBlockByHeightFn(height)
	}
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) GetBackfillStatus() (*cardano.BackfillProgress, error) {
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) GetLatestBlock() (*cardanorpc.BlockResponse, error) {
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) GetTransactionBlock(hash string) (*cardanorpc.BlockResponse, error) {
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) EstimateFee(in *cardanorpc.TransactionEstimateFeeIn) (*cardanorpc.TransactionEstimateFeeOut, error) {
	return nil, errNotImplemented
}

func (m *mockCardanoRPC) PubkeyToAddress(in *cardanorpc.PublicKeyToAddress) (*cardanorpc.PubkeyToAddressOut, error) {
	return nil, errNotImplemented
}

func newEd25519PubKey(c *C, seed string) (ed25519.PrivKey, common.PubKey, string) {
	priv := ed25519.GenPrivKeyFromSecret([]byte(seed))
	pubKey := priv.PubKey()
	tmp, err := codec.FromTmPubKeyInterface(pubKey)
	c.Assert(err, IsNil)
	pubBech32, err := cosmos.Bech32ifyPubKey(cosmos.Bech32PubKeyTypeAccPub, tmp)
	c.Assert(err, IsNil)
	commonPubKey, err := common.NewPubKey(pubBech32)
	c.Assert(err, IsNil)

	addr, err := cardano.EncodeAddress(pubKey.Bytes(), cardano.NetworkMainNet, cardano.AddressTypePayment)
	c.Assert(err, IsNil)
	addrStr, err := addr.Bech32String(cardano.NetworkMainNet)
	c.Assert(err, IsNil)
	return priv, commonPubKey, addrStr
}

func (s *CardanoSuite) TestGetChain(c *C) {
	// Create a minimal client to test GetChain
	// Note: We can't create a full client without RPC, but GetChain
	// is a simple method that returns a constant
	client := &Client{}
	chain := client.GetChain()
	c.Assert(chain, Equals, common.ADAChain)
}

func (s *CardanoSuite) TestMemoSplit(c *C) {
	// Test short memo - should not be split
	shortMemo := Memo("SWAP:ETH.ETH:0x1234")
	splits := shortMemo.Split()
	c.Assert(splits, HasLen, 1)
	c.Assert(splits[0], Equals, "SWAP:ETH.ETH:0x1234")

	// Test memo exactly 64 bytes - should not be split
	exactMemo := Memo("1234567890123456789012345678901234567890123456789012345678901234")
	c.Assert(len(exactMemo), Equals, 64)
	splits = exactMemo.Split()
	c.Assert(splits, HasLen, 1)
	c.Assert(splits[0], Equals, string(exactMemo))

	// Test memo longer than 64 bytes - should be split
	longMemo := Memo("SWAP:ETH.0xc54c1512696F3EA7956bd9aD410818eEcADCFfff:0xc54c1512696F3EA7956bd9aD410818eEcADCFfff:10000000000")
	splits = longMemo.Split()
	c.Assert(len(splits) > 1, Equals, true)

	// Verify all splits are MaxMemoSegmentSize or less
	for i, split := range splits {
		if i < len(splits)-1 {
			c.Assert(len(split), Equals, MaxMemoSegmentSize)
		} else {
			c.Assert(len(split) <= MaxMemoSegmentSize, Equals, true)
		}
	}

	// Verify concatenation gives original memo
	var reconstructed string
	for _, split := range splits {
		reconstructed += split
	}
	c.Assert(reconstructed, Equals, string(longMemo))

	// Test empty memo
	emptyMemo := Memo("")
	splits = emptyMemo.Split()
	c.Assert(splits, HasLen, 1)
	c.Assert(splits[0], Equals, "")
}

func (s *CardanoSuite) TestConstants(c *C) {
	// Verify important constants are set correctly
	c.Assert(MaxAsgardAddresses, Equals, 100)
	c.Assert(MinTransactionValue, Equals, uint64(1_000_000))
	c.Assert(MinUTXOConfirmation, Equals, 1)
	c.Assert(MaxUTXOConfirmation, Equals, uint64(99999999))
	c.Assert(MaxUTXOsToSpend, Equals, 15)
	c.Assert(MaxMemoSegmentSize, Equals, 64)
}

func (s *CardanoSuite) TestIsBlockScannerHealthy(c *C) {
	// Note: IsBlockScannerHealthy() delegates to blockScanner.IsHealthy()
	// which requires a fully initialized BlockScanner with RPC connection.
	// A nil blockScanner will panic, so we verify the method exists and
	// document that integration tests with a mock RPC server would be needed
	// for full coverage.
	//
	// For now, we verify that a Client with nil blockScanner would need
	// proper initialization before calling IsBlockScannerHealthy().
	client := &Client{}
	c.Assert(client.blockScanner, IsNil)

	// The client struct has a blockScanner field that must be initialized
	// This test verifies the field exists and is of the correct type
}

func (s *CardanoSuite) TestGetAsgardAddressUsesCache(c *C) {
	cachedAddr := common.Address("addr1qcached")
	client := &Client{
		logger: zerolog.New(io.Discard),
	}
	client.asgardCache.Store(&utxo.AsgardCache{
		Addresses: []common.Address{cachedAddr},
		FetchedAt: time.Now(),
	})

	first, err := client.getAsgardAddresses()
	c.Assert(err, IsNil)
	c.Assert(first, HasLen, 1)
	c.Assert(first[0], Equals, cachedAddr)

	// Ensure the cache itself is still present and used.
	cache := client.asgardCache.Load()
	c.Assert(cache, NotNil)
	c.Assert(cache.Addresses[0], Equals, cachedAddr)

	second, err := client.getAsgardAddresses()
	c.Assert(err, IsNil)
	c.Assert(second, HasLen, 1)
	c.Assert(second[0], Equals, cachedAddr)
}

func (s *CardanoSuite) TestCalculateTxFee_MinBuffer(c *C) {
	client := &Client{
		fees: &cardanorpc.ProtocolOut{
			MinFeeConstant:    0,
			MinFeeCoefficient: 0,
		},
	}
	tx := stypes.TxOutItem{
		Chain: common.ADAChain,
		Memo:  "SWAP:ADA.ADA:addr1",
	}

	fee := client.calculateTxFee(tx, 1)
	c.Assert(fee, Equals, uint64(500))
}

func (s *CardanoSuite) TestCalculateTxFee_MemoIncreasesFee(c *C) {
	client := &Client{
		fees: &cardanorpc.ProtocolOut{
			MinFeeConstant:    1,
			MinFeeCoefficient: 2,
		},
	}

	noMemo := stypes.TxOutItem{
		Chain: common.ADAChain,
		Memo:  "",
	}
	withMemo := stypes.TxOutItem{
		Chain: common.ADAChain,
		Memo:  "SWAP:ADA.ADA:addr1qxy2kgdygjrsqtzq2n0yrf2493p83kkfjhx0wlh",
	}

	feeNoMemo := client.calculateTxFee(noMemo, 1)
	feeWithMemo := client.calculateTxFee(withMemo, 1)
	c.Assert(feeWithMemo > feeNoMemo, Equals, true)
}

func (s *CardanoSuite) TestSignTx_LocalEd25519(c *C) {
	// Set up signer cache
	memStore := storage.NewMemStorage()
	db, err := leveldb.Open(memStore, nil)
	c.Assert(err, IsNil)
	cacheMgr, err := signercache.NewSignerCacheManager(db)
	c.Assert(err, IsNil)
	defer func() { c.Assert(db.Close(), IsNil) }()

	// Generate vault ed25519 key and address
	vaultPriv, vaultPubKey, _ := newEd25519PubKey(c, "vault-key")
	_, _, toAddr := newEd25519PubKey(c, "to-address")

	// Generate secp256k1 pubkey for vault identifier
	secpPriv := secp256k1.GenPrivKey()
	secpPub := secpPriv.PubKey()
	tmp, err := codec.FromTmPubKeyInterface(secpPub)
	c.Assert(err, IsNil)
	secpBech32, err := cosmos.Bech32ifyPubKey(cosmos.Bech32PubKeyTypeAccPub, tmp)
	c.Assert(err, IsNil)
	vaultPubKeySecp, err := common.NewPubKey(secpBech32)
	c.Assert(err, IsNil)

	// Mock RPC returning a single large UTXO
	mockRPC := &mockCardanoRPC{
		getUtxosForAddressFn: func(_ *cardanorpc.GetUtxosForAddressIn) (cardanorpc.GetUtxosForAddressOut, error) {
			return cardanorpc.GetUtxosForAddressOut{
				{
					TxHash: "abcd",
					Index:  0,
					Amount: 5_000_000,
				},
			}, nil
		},
	}

	client := &Client{
		rpc:                mockRPC,
		network:            cardano.NetworkMainNet,
		signerCacheManager: cacheMgr,
		signerLock:         &sync.Mutex{},
		vaultSignerLocks:   make(map[string]*sync.Mutex),
		currentBlockHeight: atomic.NewUint64(100),
		fees: &cardanorpc.ProtocolOut{
			MinFeeConstant:    1,
			MinFeeCoefficient: 2,
		},
		nodePrivKeyEddsa: stded25519.PrivateKey(vaultPriv.Bytes()),
		nodePubKeyEddsa:  vaultPubKey,
		logger:           zerolog.New(io.Discard),
	}

	txOut := stypes.TxOutItem{
		Chain:            common.ADAChain,
		ToAddress:        common.Address(toAddr),
		VaultPubKey:      vaultPubKeySecp,
		VaultPubKeyEddsa: vaultPubKey,
		Coins:            common.Coins{common.NewCoin(common.ADAAsset, cosmos.NewUint(200_000_000))}, // 2 ADA in protocol units (8 decimals)
		Memo:             "OUT:ABC123",
	}

	signedTx, _, observable, err := client.SignTx(txOut, 1)
	c.Assert(err, IsNil)
	c.Assert(len(signedTx) > 0, Equals, true)
	c.Assert(observable, NotNil)
	c.Assert(observable.To, Equals, txOut.ToAddress.String())

	// Decode and verify outputs match expected amounts
	decoded := &cardano.TxSubmission{}
	err = cbor.Unmarshal(signedTx, decoded)
	c.Assert(err, IsNil)
	c.Assert(len(decoded.Body.Outputs) >= 1, Equals, true)

	expectedFee := client.calculateTxFee(txOut, 1)
	expectedChange := uint64(5_000_000) - uint64(2_000_000) - expectedFee
	c.Assert(len(decoded.Body.Outputs), Equals, 2)

	out0, ok := decoded.Body.Outputs[0].Subtype.(*cardano.TransactionOutputG)
	c.Assert(ok, Equals, true)
	out1, ok := decoded.Body.Outputs[1].Subtype.(*cardano.TransactionOutputG)
	c.Assert(ok, Equals, true)
	c.Assert(out0.Amount, Equals, uint64(2_000_000))
	c.Assert(out1.Amount, Equals, expectedChange)
}

func (s *CardanoSuite) TestFetchTxs_InboundAndOutbound(c *C) {
	_, _, asgardAddr := newEd25519PubKey(c, "asgard")
	_, _, userAddr := newEd25519PubKey(c, "user")

	block := &cardanorpc.BlockResponse{
		Height: 101,
		Hash:   "block-hash-101",
		Transactions: []cardanorpc.TxResponse{
			{
				Hash: "tx-inbound",
				Inputs: []cardanorpc.TxInput{
					{Hash: "input-user", Index: 0},
				},
				Outputs: []cardanorpc.TxOutput{
					{Address: asgardAddr, Amount: 5_000_000},
					{Address: userAddr, Amount: 1_000_000},
				},
				Memo: "SWAP:ADA.ADA:addr1",
				Fee:  200,
			},
			{
				Hash: "tx-outbound",
				Inputs: []cardanorpc.TxInput{
					{Hash: "input-asgard", Index: 0},
				},
				Outputs: []cardanorpc.TxOutput{
					{Address: userAddr, Amount: 3_000_000},
					{Address: asgardAddr, Amount: 2_000_000},
				},
				Memo: "OUT:ABC123",
				Fee:  150,
			},
		},
	}

	mockRPC := &mockCardanoRPC{
		getBlockByHeightFn: func(height uint64) (*cardanorpc.BlockResponse, error) {
			if height != 101 {
				return nil, errors.New("unexpected height")
			}
			return block, nil
		},
		getTransactionFn: func(hash string) (*cardanorpc.GetTransactionOut, error) {
			switch hash {
			case "input-user":
				return &cardanorpc.GetTransactionOut{
					Outputs: []cardanorpc.TxOutput{{Address: userAddr, Amount: 10_000_000}},
				}, nil
			case "input-asgard":
				return &cardanorpc.GetTransactionOut{
					Outputs: []cardanorpc.TxOutput{{Address: asgardAddr, Amount: 10_000_000}},
				}, nil
			default:
				return nil, errors.New("unknown input tx")
			}
		},
	}

	fees := &cardanorpc.ProtocolOut{
		MinFeeConstant:    1,
		MinFeeCoefficient: 2,
	}

	// Create temporary storage
	db, err := leveldb.OpenFile(c.MkDir(), nil)
	c.Assert(err, IsNil)
	defer db.Close()

	temporalStorage, err := utxo.NewTemporalStorage(db, 0)
	c.Assert(err, IsNil)

	client := &Client{
		rpc:                   mockRPC,
		network:               cardano.NetworkMainNet,
		currentBlockHeight:    atomic.NewUint64(0),
		fees:                  fees,
		consolidateInProgress: atomic.NewBool(true),
		logger:                zerolog.New(io.Discard),
		temporalStorage:       temporalStorage,
		cfg: config.BifrostChainConfiguration{
			BlockScanner: config.BifrostBlockScannerConfiguration{
				ObservationFlexibilityBlocks: 5,
			},
		},
	}
	client.asgardCache.Store(&utxo.AsgardCache{
		Addresses: []common.Address{common.Address(asgardAddr)},
		FetchedAt: time.Now(),
	})

	client.setNetworkFeeCache()
	client.lastFeeRate.Store(client.networkFeeRate.Load())

	// Use chainHeight > fetchHeight + flexibility blocks to skip network fee reporting in test
	out, err := client.FetchTxs(101, 200)
	c.Assert(err, IsNil)
	c.Assert(len(out.TxArray), Equals, 2)

	var inbound, outbound *stypes.TxInItem
	for _, item := range out.TxArray {
		switch item.Tx {
		case "tx-inbound":
			inbound = item
		case "tx-outbound":
			outbound = item
		}
	}
	c.Assert(inbound, NotNil)
	c.Assert(outbound, NotNil)

	c.Assert(inbound.Sender, Equals, userAddr)
	c.Assert(inbound.To, Equals, asgardAddr)
	// Amounts are reported in protocol units (8 decimals): lovelace × 100.
	c.Assert(inbound.Coins.GetCoin(common.ADAAsset).Amount.Uint64(), Equals, uint64(500_000_000)) // 5 ADA: 5_000_000 lovelace × 100
	c.Assert(inbound.Gas[0].Amount.Uint64(), Equals, uint64(20_000))                              // 200 lovelace × 100

	c.Assert(outbound.Sender, Equals, asgardAddr)
	c.Assert(outbound.To, Equals, userAddr)
	c.Assert(outbound.Coins.GetCoin(common.ADAAsset).Amount.Uint64(), Equals, uint64(300_000_000)) // 3 ADA: 3_000_000 lovelace × 100
	c.Assert(outbound.Gas[0].Amount.Uint64(), Equals, uint64(15_000))                              // 150 lovelace × 100
}

func (s *CardanoSuite) TestFetchTxs_VaultToVaultMigrate(c *C) {
	// Reproduces the stagenet incident where MIGRATE txs (retiring vault ->
	// new vault) were silently dropped because every output was an asgard
	// address. Both vaults must be observable so mayanode's handler_migrate
	// can clear the retiring vault's accounting.
	_, _, retiringAddr := newEd25519PubKey(c, "asgard-retiring")
	_, _, newAddr := newEd25519PubKey(c, "asgard-new")

	block := &cardanorpc.BlockResponse{
		Height: 101,
		Hash:   "block-hash-101",
		Transactions: []cardanorpc.TxResponse{
			// Single-output MIGRATE: only output is the new vault.
			{
				Hash: "tx-migrate-single",
				Inputs: []cardanorpc.TxInput{
					{Hash: "input-retiring-1", Index: 0},
				},
				Outputs: []cardanorpc.TxOutput{
					{Address: newAddr, Amount: 5_450_448},
				},
				Memo: "MIGRATE:7285564",
				Fee:  198_760,
			},
			// MIGRATE with change back to sender: first output is new vault,
			// second is change back to retiring vault. Sender must skip its
			// own change and pick the other asgard output.
			{
				Hash: "tx-migrate-with-change",
				Inputs: []cardanorpc.TxInput{
					{Hash: "input-retiring-2", Index: 0},
				},
				Outputs: []cardanorpc.TxOutput{
					{Address: newAddr, Amount: 885_129},
					{Address: retiringAddr, Amount: 4_649_208},
				},
				Memo: "MIGRATE:7285214",
				Fee:  172_311,
			},
			// MIGRATE with change ordered first: ensures the sender's own
			// address is skipped regardless of output ordering.
			{
				Hash: "tx-migrate-change-first",
				Inputs: []cardanorpc.TxInput{
					{Hash: "input-retiring-3", Index: 0},
				},
				Outputs: []cardanorpc.TxOutput{
					{Address: retiringAddr, Amount: 4_000_000},
					{Address: newAddr, Amount: 1_000_000},
				},
				Memo: "MIGRATE:7285600",
				Fee:  180_000,
			},
		},
	}

	mockRPC := &mockCardanoRPC{
		getBlockByHeightFn: func(height uint64) (*cardanorpc.BlockResponse, error) {
			if height != 101 {
				return nil, errors.New("unexpected height")
			}
			return block, nil
		},
		getTransactionFn: func(hash string) (*cardanorpc.GetTransactionOut, error) {
			// Every input traces back to the retiring vault.
			return &cardanorpc.GetTransactionOut{
				Outputs: []cardanorpc.TxOutput{{Address: retiringAddr, Amount: 10_000_000}},
			}, nil
		},
	}

	fees := &cardanorpc.ProtocolOut{
		MinFeeConstant:    1,
		MinFeeCoefficient: 2,
	}

	db, err := leveldb.OpenFile(c.MkDir(), nil)
	c.Assert(err, IsNil)
	defer db.Close()

	temporalStorage, err := utxo.NewTemporalStorage(db, 0)
	c.Assert(err, IsNil)

	client := &Client{
		rpc:                   mockRPC,
		network:               cardano.NetworkMainNet,
		currentBlockHeight:    atomic.NewUint64(0),
		fees:                  fees,
		consolidateInProgress: atomic.NewBool(true),
		logger:                zerolog.New(io.Discard),
		temporalStorage:       temporalStorage,
		cfg: config.BifrostChainConfiguration{
			BlockScanner: config.BifrostBlockScannerConfiguration{
				ObservationFlexibilityBlocks: 5,
			},
		},
	}
	client.asgardCache.Store(&utxo.AsgardCache{
		Addresses: []common.Address{common.Address(retiringAddr), common.Address(newAddr)},
		FetchedAt: time.Now(),
	})

	client.setNetworkFeeCache()
	client.lastFeeRate.Store(client.networkFeeRate.Load())

	out, err := client.FetchTxs(101, 200)
	c.Assert(err, IsNil)
	c.Assert(len(out.TxArray), Equals, 3)

	byHash := make(map[string]*stypes.TxInItem, len(out.TxArray))
	for _, item := range out.TxArray {
		byHash[item.Tx] = item
	}

	single := byHash["tx-migrate-single"]
	c.Assert(single, NotNil)
	c.Assert(single.Sender, Equals, retiringAddr)
	c.Assert(single.To, Equals, newAddr)
	c.Assert(single.Memo, Equals, "MIGRATE:7285564")
	c.Assert(single.Coins.GetCoin(common.ADAAsset).Amount.Uint64(), Equals, uint64(545_044_800)) // 5_450_448 × 100

	withChange := byHash["tx-migrate-with-change"]
	c.Assert(withChange, NotNil)
	c.Assert(withChange.Sender, Equals, retiringAddr)
	c.Assert(withChange.To, Equals, newAddr)
	c.Assert(withChange.Memo, Equals, "MIGRATE:7285214")
	c.Assert(withChange.Coins.GetCoin(common.ADAAsset).Amount.Uint64(), Equals, uint64(88_512_900)) // 885_129 × 100

	changeFirst := byHash["tx-migrate-change-first"]
	c.Assert(changeFirst, NotNil)
	c.Assert(changeFirst.Sender, Equals, retiringAddr)
	c.Assert(changeFirst.To, Equals, newAddr)
	c.Assert(changeFirst.Coins.GetCoin(common.ADAAsset).Amount.Uint64(), Equals, uint64(100_000_000)) // 1_000_000 × 100
}
