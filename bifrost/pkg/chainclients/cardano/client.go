package cardano

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"sync"
	stdsync "sync/atomic"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/fxamacker/cbor/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	tmed25519 "github.com/tendermint/tendermint/crypto/ed25519"
	"gitlab.com/mayachain/cardano-go"
	cardanorpc "gitlab.com/mayachain/cardano-go/rpcclient"
	tssp "gitlab.com/mayachain/mayanode/bifrost/tss/go-tss/tss"
	"go.uber.org/atomic"

	"gitlab.com/mayachain/mayanode/bifrost/blockscanner"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	stypes "gitlab.com/mayachain/mayanode/bifrost/mayaclient/types"
	"gitlab.com/mayachain/mayanode/bifrost/metrics"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/runners"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/signercache"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/utxo"
	"gitlab.com/mayachain/mayanode/bifrost/tss"
	btypes "gitlab.com/mayachain/mayanode/bifrost/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/config"
	"gitlab.com/mayachain/mayanode/constants"
	mem "gitlab.com/mayachain/mayanode/x/mayachain/memo"
	mtypes "gitlab.com/mayachain/mayanode/x/mayachain/types"
)

const (
	MaxAsgardAddresses  = 100
	MinTransactionValue = uint64(1_000_000)
	MinADAConfirmations = uint64(2)
	MinUTXOConfirmation = 1
	MaxUTXOConfirmation = uint64(99999999)
	MaxUTXOsToSpend     = 15
	MaxMemoSegmentSize  = 64
	// EstimateAverageTxSize is the estimated average transaction size in bytes for Cardano
	// A typical Cardano transaction with 1-2 inputs, 2 outputs, and memo is ~350-400 bytes
	EstimateAverageTxSize = uint64(350)
)

func NewClient(
	mayaKeys *mayaclient.Keys,
	cfg config.BifrostChainConfiguration,
	server *tssp.TssServer,
	bridge mayaclient.MayachainBridge,
	metrics *metrics.Metrics,
) (client *Client, err error) {
	var network cardano.Network
	switch common.CurrentChainNetwork {
	case common.MockNet:
		network = cardano.NetworkPrivateNet
	case common.TestNet:
		network = cardano.NetworkPreProd
	case common.MainNet, common.StageNet:
		network = cardano.NetworkMainNet
	}

	rpc, err := cardanorpc.NewHttpRpcClient(cfg.RPCHost, network)
	if err != nil {
		return
	}

	client = &Client{
		cfg:                   cfg,
		logger:                log.Logger.With().Str("module", "cardano").Logger(),
		rpc:                   rpc,
		bridge:                bridge,
		metrics:               metrics,
		stopchan:              make(chan struct{}),
		wg:                    &sync.WaitGroup{},
		network:               network,
		consolidateInProgress: atomic.NewBool(false),
		signerLock:            &sync.Mutex{},
		vaultSignerLocks:      make(map[string]*sync.Mutex),
		currentBlockHeight:    atomic.NewUint64(0),
	}

	status, err := rpc.GetStatus()
	if err != nil {
		return
	}
	client.fees = status.Protocol
	client.setNetworkFeeCache()

	var path string
	if len(cfg.BlockScanner.DBPath) > 0 {
		path = fmt.Sprintf("%s/%s", cfg.BlockScanner.DBPath, cfg.BlockScanner.ChainID)
	}
	storage, err := blockscanner.NewBlockScannerStorage(path, cfg.ScannerLevelDB)
	if err != nil {
		err = fmt.Errorf("fail to create blockscanner storage: %w", err)
		return
	}

	client.blockScanner, err = blockscanner.NewBlockScanner(cfg.BlockScanner, storage, metrics, bridge, client)
	if err != nil {
		err = fmt.Errorf("fail to create block scanner: %w", err)
		return
	}

	client.tssKeySigner, err = tss.NewKeySign(server, bridge)
	if err != nil {
		err = fmt.Errorf("fail to create tss signer: %w", err)
		return
	}

	client.temporalStorage, err = utxo.NewTemporalStorage(storage.GetInternalDb(), cfg.MempoolTxIDCacheSize)
	if err != nil {
		err = fmt.Errorf("fail to create utxo accessor: %w", err)
		return
	}

	client.signerCacheManager, err = signercache.NewSignerCacheManager(storage.GetInternalDb())
	if err != nil {
		err = fmt.Errorf("fail to create signer cache manager,err: %w", err)
		return
	}

	mayaPrivateKey, err := mayaKeys.GetPrivateKey()
	if err != nil {
		return nil, fmt.Errorf("fail to get mayachain private key: %w", err)
	}

	tendermintPubKey, err := codec.ToTmPubKeyInterface(mayaPrivateKey.PubKey())
	if err != nil {
		err = fmt.Errorf("fail to get tm pub key: %w", err)
		return
	}

	client.nodePubKey, err = common.NewPubKeyFromCrypto(tendermintPubKey)
	if err != nil {
		err = fmt.Errorf("fail to get the node pubkey: %w", err)
		return
	}

	// Get ed25519 keys for local signing bypass (used in single-node mocknet)
	eddsaPrivKey, err := mayaKeys.GetPrivateKeyEDDSA()
	if err != nil {
		// Not fatal - TSS signing will still work in multi-node setups
		client.logger.Warn().Err(err).Msg("fail to get ed25519 private key, local signing disabled")
	} else {
		// cosmos sdk ed25519.PrivKey.Key is the full 64-byte ed25519 private key
		client.nodePrivKeyEddsa = eddsaPrivKey.Key
		// Derive public key and convert to common.PubKey via tendermint type
		eddsaPubKeyBytes, ok := client.nodePrivKeyEddsa.Public().(ed25519.PublicKey)
		if !ok {
			client.logger.Warn().Msg("fail to derive ed25519 public key, local signing disabled")
		} else {
			tmEddsaPubKey := tmed25519.PubKey(eddsaPubKeyBytes)
			client.nodePubKeyEddsa, err = common.NewPubKeyFromCrypto(tmEddsaPubKey)
			if err != nil {
				client.logger.Warn().Err(err).Msg("fail to convert ed25519 public key, local signing disabled")
				client.nodePrivKeyEddsa = nil
			} else {
				client.logger.Info().Str("node_eddsa_pubkey", client.nodePubKeyEddsa.String()).Msg("ed25519 local signing enabled")
			}
		}
	}

	return
}

type Client struct {
	cfg                     config.BifrostChainConfiguration
	rpc                     cardanorpc.RpcClient
	blockScanner            *blockscanner.BlockScanner
	tssKeySigner            *tss.KeySign
	stopchan                chan struct{}
	globalErrataQueue       chan<- stypes.ErrataBlock
	globalSolvencyQueue     chan<- stypes.Solvency
	wg                      *sync.WaitGroup
	bridge                  mayaclient.MayachainBridge
	metrics                 *metrics.Metrics
	temporalStorage         *utxo.TemporalStorage
	logger                  zerolog.Logger
	signerCacheManager      *signercache.CacheManager
	network                 cardano.Network
	asgardCache             stdsync.Pointer[utxo.AsgardCache]
	signerLock              *sync.Mutex
	lastSolvencyCheckHeight stdsync.Int64
	consolidateInProgress   *atomic.Bool
	vaultSignerLocks        map[string]*sync.Mutex
	nodePubKey              common.PubKey
	nodePubKeyEddsa         common.PubKey      // Node's ed25519 pubkey for local signing check
	nodePrivKeyEddsa        ed25519.PrivateKey // Node's ed25519 private key for local signing
	currentBlockHeight      *atomic.Uint64
	fees                    *cardanorpc.ProtocolOut
	networkFeeSize          atomic.Uint64
	networkFeeRate          atomic.Uint64
	lastFeeRate             atomic.Uint64
}

func (c *Client) ShouldReportSolvency(height int64) bool {
	return height-c.lastSolvencyCheckHeight.Load() > 5
}

func (c *Client) ReportSolvency(height int64) error {
	if !c.ShouldReportSolvency(height) {
		return nil
	}
	asgardVaults, err := c.bridge.GetAsgards()
	if err != nil {
		return fmt.Errorf("fail to get asgards,err: %w", err)
	}
	for _, asgard := range asgardVaults {
		// For ADA (ed25519 chain), use PubKeyEddsa to derive the correct address
		if asgard.PubKeyEddsa.IsEmpty() {
			c.logger.Warn().Str("vault", asgard.PubKey.String()).Msg("vault missing PubKeyEddsa, skipping solvency check")
			continue
		}
		pubkeyForAddress := asgard.PubKeyEddsa
		acct, err := c.GetAccount(pubkeyForAddress, nil)
		if err != nil {
			c.logger.Err(err).Msgf("fail to get account balance")
			continue
		}
		feeSize, feeRate := c.GetNetworkFee()
		// minGas must be in protocol units (8 decimals) to match acct.Coins and asgard.Coins.
		// feeSize×feeRate is in lovelace, so convert via fromADAToMayachain before passing
		// to IsVaultSolvent.
		minGasLovelace := common.NewCoin(common.ADAAsset, cosmos.NewUint(feeSize).MulUint64(feeRate).MulUint64(3))
		minGas := fromADAToMayachain(minGasLovelace.Amount.Uint64()).Amount

		if runners.IsVaultSolvent(common.ADAChain, acct, asgard, minGas) && c.IsBlockScannerHealthy() {
			// when vault is solvent, don't need to report solvency
			continue
		}
		select {
		case c.globalSolvencyQueue <- stypes.Solvency{
			Height: height,
			Chain:  common.ADAChain,
			PubKey: asgard.PubKey, // Always use secp256k1 as vault identifier
			Coins:  acct.Coins,
		}:
		case <-time.After(constants.MayachainBlockTime):
			c.logger.Info().Msgf("fail to send solvency info to MAYAChain, timeout")
		}
	}
	c.lastSolvencyCheckHeight.Store(height)
	return nil
}

func (c *Client) FetchMemPool(_ int64) (stypes.TxIn, error) {
	return stypes.TxIn{}, nil
}

// FetchTxs Returns transaction info for a given block height.
//
// fetchHeight - The height of the block to be fetched.
// chainHeight - The absolute highest known height of the network.
func (c *Client) FetchTxs(fetchHeight, chainHeight int64) (out stypes.TxIn, err error) {
	out = stypes.TxIn{
		Chain:   common.ADAChain,
		TxArray: []*stypes.TxInItem{},
	}

	c.logger.Debug().Msgf("fetch txs for block height: %d", fetchHeight)

	block, err := c.rpc.GetBlockByHeight(uint64(fetchHeight))
	if err != nil {
		err = fmt.Errorf("fail to get block: %w", err)
		return
	}

	// Validate block has a hash before processing (adapted from Bitcoin client pattern).
	// Note: We only check Hash because Cardano RPC does not expose PreviousHash.
	if block.Hash == "" {
		err = fmt.Errorf("invalid block: missing hash at height %d", fetchHeight)
		return
	}

	// NOTE: Cardano RPC block response does not expose PreviousHash, and we don't scan mempool.
	// Block meta is used for self-tx tracking only for now.
	blockHeight := int64(block.Height)
	blockMeta, err := c.temporalStorage.GetBlockMeta(blockHeight)
	if err != nil {
		err = fmt.Errorf("fail to get block meta from storage: %w", err)
		return
	}
	if blockMeta == nil {
		blockMeta = utxo.NewBlockMeta("", blockHeight, block.Hash)
	} else {
		blockMeta.PreviousHash = ""
		blockMeta.BlockHash = block.Hash
	}

	if err = c.temporalStorage.SaveBlockMeta(blockHeight, blockMeta); err != nil {
		err = fmt.Errorf("fail to save block meta into storage: %w", err)
		return
	}

	// Prune old block metas and observed txs beyond reorg window
	pruneHeight := blockHeight - c.cfg.BlockScanner.MaxReorgRescanBlocks
	if pruneHeight > 0 {
		defer func() {
			if pruneErr := c.temporalStorage.PruneBlockMeta(pruneHeight, func(*utxo.BlockMeta) bool { return true }); pruneErr != nil {
				c.logger.Err(pruneErr).Msgf("fail to prune block meta, height(%d)", pruneHeight)
			}
			if pruneErr := c.temporalStorage.PruneObservedTxBeforeHeight(pruneHeight); pruneErr != nil {
				c.logger.Err(pruneErr).Msgf("fail to prune observed txs, height(%d)", pruneHeight)
			}
		}()
	}

	c.currentBlockHeight.Store(uint64(fetchHeight))
	c.logger.Debug().Msgf("stored block height: %d", fetchHeight)

	// Iterate through transactions in the block
	for txIndex, tx := range block.Transactions {
		if len(tx.Inputs) == 0 {
			continue
		}
		// Allow up to 4 outputs to accommodate wallets that produce
		// multi-change outputs (matching Bitcoin's approach).
		if len(tx.Outputs) == 0 || len(tx.Outputs) > 4 {
			continue
		}

		// Validate memo length only - let mayanode validate the memo content
		memo := tx.Memo
		if len(memo) > constants.MaxMayaMemoSize {
			c.logger.Warn().
				Str("tx", tx.Hash).
				Int("memo_len", len(memo)).
				Int("max_len", constants.MaxMayaMemoSize).
				Msg("memo longer than max allowed length, skipping tx")
			continue
		}

		// Get the first input transaction to find sender address
		firstInputTx, err2 := c.rpc.GetTransaction(tx.Inputs[0].Hash)
		if err2 != nil {
			c.logger.Error().Err(err2).Msgf("failed to get input tx %s at height %d index %d", tx.Inputs[0].Hash, fetchHeight, txIndex)
			continue
		}

		// Get sender address from the input transaction's output
		if int(tx.Inputs[0].Index) >= len(firstInputTx.Outputs) {
			c.logger.Error().Msgf("input index %d out of range for tx %s", tx.Inputs[0].Index, tx.Inputs[0].Hash)
			continue
		}
		senderAddress := firstInputTx.Outputs[tx.Inputs[0].Index].Address

		// Determine if this is an inbound (user -> vault) or outbound (vault -> user) transaction
		// by checking if the sender is an asgard vault address
		isSenderAsgard := c.isAsgardAddress(senderAddress)

		// Find the appropriate output based on transaction direction
		var targetOutput *cardanorpc.TxOutput
		c.logger.Debug().Str("tx", tx.Hash).Int("num_outputs", len(tx.Outputs)).Bool("sender_is_asgard", isSenderAsgard).Msg("checking outputs")
		for i := range tx.Outputs {
			outputAddr := tx.Outputs[i].Address
			isOutputAsgard := c.isAsgardAddress(outputAddr)
			c.logger.Debug().Str("tx", tx.Hash).Int("output_index", i).Str("output_address", outputAddr).Bool("output_is_asgard", isOutputAsgard).Msg("checking output")

			if isSenderAsgard {
				// Outbound tx (vault -> user): find the first output that is NOT going to the vault
				// The other output is change back to the vault
				if !isOutputAsgard {
					c.logger.Info().Str("tx", tx.Hash).Str("to_address", outputAddr).Msg("found outbound output (vault -> user)")
					targetOutput = &tx.Outputs[i]
					break
				}
			} else {
				// Inbound tx (user -> vault): find the output going TO the vault
				// The other output is change back to the user
				if isOutputAsgard {
					c.logger.Info().Str("tx", tx.Hash).Str("vault_address", outputAddr).Msg("found inbound output (user -> vault)")
					targetOutput = &tx.Outputs[i]
					break
				}
			}
		}
		// vault -> vault tx (MIGRATE, yggdrasil return, consolidate): no non-asgard
		// output exists, so pick the first asgard output that is not change back to
		// the sender. Skipping these silently was causing MIGRATEs to be lost,
		// stranding accounting on the retiring vault and triggering false insolvency.
		if targetOutput == nil && isSenderAsgard {
			for i := range tx.Outputs {
				if !strings.EqualFold(tx.Outputs[i].Address, senderAddress) {
					c.logger.Info().Str("tx", tx.Hash).Str("to_address", tx.Outputs[i].Address).Msg("found vault-to-vault output")
					targetOutput = &tx.Outputs[i]
					break
				}
			}
		}
		if targetOutput == nil {
			c.logger.Debug().Str("tx", tx.Hash).Bool("sender_is_asgard", isSenderAsgard).Msg("no matching output found, skipping")
			continue
		}

		out.TxArray = append(out.TxArray, &stypes.TxInItem{
			BlockHeight: fetchHeight,
			Tx:          tx.Hash,
			Sender:      senderAddress,
			To:          targetOutput.Address,
			Coins:       common.Coins{fromADAToMayachain(targetOutput.Amount)},
			Memo:        memo,
			Gas:         common.Gas{fromADAToMayachain(tx.Fee)},
		})
	}

	// Report network fee and solvency if within flexibility blocks of tip
	if chainHeight-fetchHeight <= c.cfg.BlockScanner.ObservationFlexibilityBlocks {
		if err := c.sendNetworkFee(fetchHeight); err != nil {
			c.logger.Err(err).Msg("fail to send network fee")
		}
		if c.IsBlockScannerHealthy() {
			if err := c.ReportSolvency(fetchHeight); err != nil {
				c.logger.Err(err).Msgf("fail to send solvency info to MAYAChain")
			}
		}
	}

	if !c.consolidateInProgress.Load() {
		c.wg.Add(1)
		c.consolidateInProgress.Store(true)
		go c.consolidateUTXOs()
	}

	return
}

// sendNetworkFee sends the network fee for ADA chain to MAYAChain
// Cardano uses a linear fee model: fee = A + B * size(tx)
// where A = MinFeeConstant and B = MinFeeCoefficient (fee per byte)
func (c *Client) sendNetworkFee(height int64) error {
	// Calculate a consistent (size, rate) pair using Cardano's linear fee model:
	// fee = A + B * size
	txSize, feeRate := c.GetNetworkFee()

	// Only send if fee changed or periodically (every 100 blocks) to ensure fee is set
	if c.lastFeeRate.Load() != feeRate || height%100 == 0 {
		c.metrics.GetCounter(metrics.GasPriceChange(common.ADAChain)).Inc()
		txid, err := c.bridge.PostNetworkFee(height, common.ADAChain, txSize, feeRate)
		if err != nil {
			return fmt.Errorf("fail to post network fee to mayachain: %w", err)
		}
		c.lastFeeRate.Store(feeRate)
		c.logger.Debug().Str("txid", txid.String()).Uint64("txSize", txSize).Uint64("feeRate", feeRate).Msg("send network fee to MAYAChain successfully")
	}
	return nil
}

func (c *Client) SignTx(tx stypes.TxOutItem, mayachainHeight int64) (signedTx []byte, checkpoint []byte, observable *stypes.TxInItem, err error) {
	if !tx.Chain.Equals(common.ADAChain) {
		err = errors.New("not Cardano chain")
		return
	}

	// skip outbounds without coins
	if tx.Coins.IsEmpty() {
		return
	}

	// skip outbounds that have been signed
	if c.signerCacheManager.HasSigned(tx.CacheHash()) {
		c.logger.Info().Msgf("transaction(%+v), signed before , ignore", tx)
		return
	}

	// decode and validate the destination address
	toAddress, err := cardano.DecodeAddress(string(tx.ToAddress), c.network)
	if err != nil {
		return
	}

	// only one keysign per chain at a time
	vaultSignerLock := c.getVaultSignerLock(tx.VaultPubKey.String())
	if vaultSignerLock == nil {
		c.logger.Error().Msgf("fail to get signer lock for vault pub key: %s", tx.VaultPubKey.String())
		err = fmt.Errorf("fail to get signer lock")
		return
	}
	vaultSignerLock.Lock()
	defer vaultSignerLock.Unlock()

	// TODO: Checkpoint?

	// For ADA (ed25519 chain), we must use VaultPubKeyEddsa for address derivation
	// VaultPubKey is secp256k1 and cannot be used directly as an ed25519 public key
	if tx.VaultPubKeyEddsa.IsEmpty() {
		err = fmt.Errorf("VaultPubKeyEddsa is required for ADA chain signing")
		return
	}
	fromPublicKey, err := c.commonPubKeyToED25519(tx.VaultPubKeyEddsa)
	if err != nil {
		return
	}

	fromAddress, err := cardano.EncodeAddress(fromPublicKey, c.network, cardano.AddressTypePayment)
	if err != nil {
		return
	}

	var utxos []cardanorpc.Utxo
	utxoRsp, err := c.rpc.GetUtxosForAddress(&cardanorpc.GetUtxosForAddressIn{Address: fromAddress})
	if err != nil {
		return
	}
	utxos = utxoRsp

	// Convert protocol units (8 decimals) → lovelace (6 decimals) for on-chain use.
	// Round DOWN (truncate) so the observed on-chain amount converts back to exactly
	// the scheduled protocol amount. Rounding up would cause observed > scheduled,
	// triggering a MAYAChain security event and validator slash.
	coin := tx.Coins.GetCoin(common.ADAAsset)
	sendAmount := fromMayachainToADA(coin)

	// Use the live minimum UTxO threshold from protocol params; fall back to
	// the compile-time constant if fees haven't been fetched yet.
	minUtxo := MinTransactionValue
	if c.fees != nil && c.fees.MinUtxoThreshold > 0 {
		minUtxo = c.fees.MinUtxoThreshold
	}

	// Guard before any RPC calls: skip outbounds whose send amount is below the
	// minimum UTxO threshold. Cardano nodes reject such outputs
	// (BabbageOutputTooSmallUTxO). Returning nil,nil,nil,nil signals the signer
	// to discard this item without blocking other outbounds in the queue.
	// MAYAChain's DustThreshold prevents these from being scheduled in the first
	// place; this is a defence-in-depth check for any that slip through.
	if sendAmount < minUtxo {
		c.logger.Warn().
			Uint64("send_lovelace", sendAmount).
			Uint64("min_utxo_lovelace", minUtxo).
			Str("in_hash", tx.InHash.String()).
			Msg("ADA outbound below minimum UTxO threshold, skipping")
		return nil, nil, nil, nil
	}

	var (
		currentAmount uint64
		inputs        []cardano.TransactionInput
		fee           uint64
	)

	for _, utxo := range utxos {
		if len(inputs) >= MaxUTXOsToSpend {
			break
		}

		inputs = append(inputs, cardano.TransactionInput{
			Txid:  cardano.HexString(utxo.TxHash).Bytes(),
			Index: int64(utxo.Index),
		})
		if currentAmount > math.MaxUint64-utxo.Amount {
			return nil, nil, nil, fmt.Errorf("UTXO accumulation overflow")
		}
		currentAmount += utxo.Amount

		fee = c.calculateTxFee(tx, len(inputs))
		if fee > math.MaxUint64-sendAmount {
			return nil, nil, nil, fmt.Errorf("send amount + fee overflow")
		}
		if currentAmount >= sendAmount+fee {
			break
		}
	}

	if fee > math.MaxUint64-sendAmount {
		return nil, nil, nil, fmt.Errorf("send amount + fee overflow")
	}
	if currentAmount < sendAmount+fee {
		return nil, nil, nil, fmt.Errorf("insufficient balance: have %d need %d+%d", currentAmount, sendAmount, fee)
	}
	redeemAmount := sendAmount // lovelace, same as sendAmount
	changeAmount := currentAmount - sendAmount - fee

	// Handle dust change: if change is below minimum UTXO requirement, add it to fee.
	if changeAmount > 0 && changeAmount < minUtxo {
		c.logger.Info().Uint64("change", changeAmount).Uint64("min_utxo", minUtxo).Msg("change below minimum UTXO, adding to fee")
		fee += changeAmount
		changeAmount = 0
	}

	taggedInputs := cardano.WithCborTag[[]cardano.TransactionInput]{
		Tag:   int64(258), // CBOR tag 258 for set encoding (standard Cardano encoding)
		Value: inputs,
	}

	// Build outputs: always include destination, only include change if non-zero
	outputs := []cardano.SubtypeOf[cardano.TransactionOutput]{
		{
			Subtype: &cardano.TransactionOutputG{
				Address: toAddress,
				Amount:  redeemAmount,
			},
		},
	}
	if changeAmount > 0 {
		outputs = append(outputs, cardano.SubtypeOf[cardano.TransactionOutput]{
			Subtype: &cardano.TransactionOutputG{
				Address: fromAddress,
				Amount:  changeAmount,
			},
		})
	}

	txSubmission := &cardano.TxSubmission{
		Body: cardano.TxSubmissionBody{
			Inputs:  taggedInputs,
			Outputs: outputs,
			Fee:     fee,
		},
		AlonzoEval: true,
	}

	if len(tx.Memo) != 0 {
		txSubmission.AuxiliaryData = &cardano.AuxData{
			Value: cardano.KVSlice{
				{K: "Tag", V: uint64(259)},
				{K: "Content", V: cardano.KVSlice{
					{K: 0, V: cardano.KVSlice{
						{K: 0, V: cardano.KVSlice{
							{K: cardano.MayaProtocolAuxKey, V: cardano.KVSlice{
								{K: "memo", V: Memo(tx.Memo).Split()},
							}},
						}},
					}},
				}},
			},
		}

		txSubmission.Body.AuxiliaryDataHash, err = cardano.BlakeHash(txSubmission.AuxiliaryData)
		if err != nil {
			return
		}
	}

	txHash, err := txSubmission.Hash()
	if err != nil {
		return
	}

	// Sign the transaction
	var signature []byte
	if c.nodePrivKeyEddsa != nil && c.nodePubKeyEddsa.Equals(tx.VaultPubKeyEddsa) {
		// Local signing: node's ed25519 pubkey matches vault's ed25519 pubkey (single-node mocknet)
		c.logger.Info().Msg("using local ed25519 signing (single-node mocknet)")
		signature = ed25519.Sign(c.nodePrivKeyEddsa, txHash)
	} else {
		// TSS signing: uses the ed25519 pubkey (VaultPubKeyEddsa) since TSS stores local state by pubkey
		signature, _, err = c.tssKeySigner.RemoteSign(txHash, common.SigningAlgoEd25519, tx.VaultPubKeyEddsa.String())
		if err != nil {
			return
		}
	}

	if !ed25519.Verify(fromPublicKey, txHash, signature) {
		err = errors.New("failed to verify signature")
		return
	}

	txSubmission.Witness = cardano.TxSubmissionWitness{
		Signers: cardano.WithCborTag[[]cardano.TxSigner]{
			Tag: 258, // CBOR tag 258 for set encoding (matching cardano-cli output)
			Value: []cardano.TxSigner{
				{
					Key:       cardano.HexBytes(fromPublicKey),
					Signature: signature,
				},
			},
		},
	}

	signedTx, err = cbor.Marshal(txSubmission)
	if err != nil {
		return
	}

	// For ADA (ed25519 chain), derive sender address from VaultPubKeyEddsa
	if sender, senderErr := tx.VaultPubKeyEddsa.GetAddress(tx.Chain); senderErr == nil {
		chainHeight := c.currentBlockHeight.Load()
		observable = stypes.NewTxInItem(
			int64(chainHeight)+1,
			txHash.String(),
			tx.Memo,
			sender.String(),
			tx.ToAddress.String(),
			// Report in protocol units (8 decimals) based on what was actually sent on-chain.
			common.NewCoins(fromADAToMayachain(redeemAmount)),
			common.Gas(common.NewCoins(fromADAToMayachain(fee))),
			tx.VaultPubKey,
			"",
			"",
			nil,
		)
	}

	return
}

func (c *Client) BroadcastTx(txOut stypes.TxOutItem, signedTx []byte) (string, error) {
	txSubmission := &cardano.TxSubmission{}
	if err := cbor.Unmarshal(signedTx, txSubmission); err != nil {
		return "", fmt.Errorf("fail to deserialize payload: %w", err)
	}

	hash, err := txSubmission.Hash()
	if err != nil {
		return "", fmt.Errorf("fail to get tx hash: %w", err)
	}
	txHash := hash.String()

	// Broadcast
	_, err = c.rpc.BroadcastTx(&cardanorpc.BroadcastTxIn{
		TxHex: hex.EncodeToString(signedTx),
	})
	if err != nil {
		return "", fmt.Errorf("fail to broadcast transaction to chain: %w", err)
	}

	c.logger.Info().Str("hash", txHash).Msg("broadcast to ADA chain successfully")

	// Register as self-transaction in block meta for UTXO chaining (after successful broadcast)
	height := int64(c.currentBlockHeight.Load())
	bm, err := c.temporalStorage.GetBlockMeta(height)
	if err != nil {
		c.logger.Err(err).Msgf("fail to get block meta for height: %d", height)
	}
	if bm == nil {
		bm = utxo.NewBlockMeta("", height, "")
	}
	bm.AddSelfTransaction(txHash)
	if err := c.temporalStorage.SaveBlockMeta(height, bm); err != nil {
		c.logger.Err(err).Msg("fail to save block meta")
	}

	if err := c.signerCacheManager.SetSigned(txOut.CacheHash(), txOut.CacheVault(c.GetChain()), txHash); err != nil {
		c.logger.Err(err).Msgf("fail to mark tx out item (%+v) as signed", txOut)
	}

	return txHash, nil
}

func (c *Client) GetHeight() (height int64, err error) {
	heightOut, err := c.rpc.GetHeight()
	if err != nil {
		return
	}
	return int64(heightOut.Height), nil
}

// GetNetworkFee returns current network fee details
func (c *Client) GetNetworkFee() (transactionSize, transactionFeeRate uint64) {
	return c.networkFeeSize.Load(), c.networkFeeRate.Load()
}

func (c *Client) GetBlockScannerHeight() (int64, error) {
	return c.blockScanner.PreviousHeight(), nil
}

func (c *Client) GetLatestTxForVault(vault string) (string, string, error) {
	lastObserved, err := c.signerCacheManager.GetLatestRecordedTx(stypes.InboundCacheKey(vault, c.GetChain().String()))
	if err != nil {
		return "", "", err
	}
	lastBroadCasted, err := c.signerCacheManager.GetLatestRecordedTx(stypes.BroadcastCacheKey(vault, c.GetChain().String()))
	return lastObserved, lastBroadCasted, err
}

func (c *Client) GetAddress(poolPubKey common.PubKey) string {
	addr, err := poolPubKey.GetAddress(common.ADAChain)
	if err != nil {
		c.logger.Error().Err(err).Str("pool_pub_key", poolPubKey.String()).Msg("fail to get pool address")
		return ""
	}
	return addr.String()
}

func (c *Client) GetAccount(poolPubKey common.PubKey, height *big.Int) (account common.Account, err error) {
	address := c.GetAddress(poolPubKey)
	return c.GetAccountByAddress(address, height)
}

func (c *Client) GetAccountByAddress(address string, height *big.Int) (account common.Account, err error) {
	if height != nil {
		c.logger.Error().Msg("height was provided but will be ignored")
	}

	addr := &cardano.Address{}
	if err = addr.ParseBech32String(address, c.network); err != nil {
		return
	}

	utxos, err := c.rpc.GetUtxosForAddress(&cardanorpc.GetUtxosForAddressIn{
		Address: *addr,
	})
	if err != nil {
		return
	}

	var totalValue uint64
	for _, utxo := range utxos {
		totalValue += utxo.Amount
	}

	account = common.NewAccount(
		0,
		0,
		common.Coins{fromADAToMayachain(totalValue)},
		false,
	)

	return
}

func (c *Client) GetChain() common.Chain {
	return common.ADAChain
}

func (c *Client) OnObservedTxIn(txIn stypes.TxInItem, blockHeight int64) {
	blockMeta, err := c.temporalStorage.GetBlockMeta(blockHeight)
	if err != nil {
		c.logger.Err(err).Msgf("fail to get block meta on block height(%d)", blockHeight)
		return
	}
	if blockMeta == nil {
		blockMeta = utxo.NewBlockMeta("", blockHeight, "")
	}
	if _, err = c.temporalStorage.TrackObservedTx(txIn.Tx, blockHeight); err != nil {
		c.logger.Err(err).Msgf("fail to add hash (%s) to observed tx cache", txIn.Tx)
	}
	if c.isAsgardAddress(txIn.Sender) {
		c.logger.Debug().Msgf("add hash %s as self transaction,block height:%d", txIn.Tx, blockHeight)
		blockMeta.AddSelfTransaction(txIn.Tx)
	} else {
		// add the transaction to block meta
		blockMeta.AddCustomerTransaction(txIn.Tx)
	}
	if err = c.temporalStorage.SaveBlockMeta(blockHeight, blockMeta); err != nil {
		c.logger.Err(err).Msgf("fail to save block meta to storage,block height(%d)", blockHeight)
	}
	// update the signer cache
	m, err := mem.ParseMemo(common.LatestVersion, txIn.Memo)
	if err != nil {
		c.logger.Err(err).Msgf("fail to parse memo: %s", txIn.Memo)
		return
	}
	if !m.IsOutbound() {
		return
	}
	if m.GetTxID().IsEmpty() {
		return
	}
	if err := c.signerCacheManager.SetSigned(txIn.CacheHash(c.GetChain(), m.GetTxID().String()), txIn.CacheVault(c.GetChain()), txIn.Tx); err != nil {
		c.logger.Err(err).Msg("fail to update signer cache")
	}
}

func (c *Client) Start(globalTxsQueue chan stypes.TxIn, globalErrataQueue chan stypes.ErrataBlock, globalSolvencyQueue chan stypes.Solvency, exInfoDispatcher btypes.ExInfoDispatcher) {
	c.globalErrataQueue = globalErrataQueue
	c.globalSolvencyQueue = globalSolvencyQueue
	c.tssKeySigner.Start()
	c.blockScanner.Start(globalTxsQueue, exInfoDispatcher)
	c.wg.Add(1)
	go runners.SolvencyCheckRunner(c.GetChain(), c, c.bridge, c.stopchan, c.wg, constants.MayachainBlockTime)
}

func (c *Client) GetConfig() config.BifrostChainConfiguration {
	return c.cfg
}

// getBlockRequiredConfirmation returns a fixed confirmation floor scaled by
// ConfMultiplierBasisPoints-ADA and capped by MaxConfirmations-ADA (if set).
func (c *Client) getBlockRequiredConfirmation(txIn stypes.TxIn) (int64, error) {
	confMul, err := utxo.GetConfMulBasisPoint(c.GetChain().String(), c.bridge)
	if err != nil {
		c.logger.Err(err).Msgf("fail to get conf multiplier mimir value for %s", c.GetChain().String())
	}
	confirm := MinADAConfirmations * confMul.Uint64() / constants.MaxBasisPts
	if confirm < MinADAConfirmations {
		confirm = MinADAConfirmations
	}

	confirm, err2 := utxo.MaxConfAdjustment(confirm, c.GetChain().String(), c.bridge)
	if err2 != nil {
		c.logger.Err(err2).Msgf("fail to get max conf value adjustment for %s", c.GetChain().String())
	}

	c.logger.Debug().Msgf("Required tx confirmation:%d", confirm)
	return int64(confirm), nil
}

func (c *Client) GetConfirmationCount(txIn stypes.TxIn) int64 {
	if len(txIn.TxArray) == 0 {
		return 0
	}
	// MemPool items doesn't need confirmation
	if txIn.MemPool {
		return 0
	}
	confirm, err := c.getBlockRequiredConfirmation(txIn)
	c.logger.Info().Msgf("confirmation required: %d", confirm)
	if err != nil {
		c.logger.Err(err).Msg("fail to get block confirmation")
		return 0
	}
	return confirm
}

func (c *Client) ConfirmationCountReady(txIn stypes.TxIn) bool {
	if len(txIn.TxArray) == 0 {
		return true
	}
	if txIn.MemPool {
		return true
	}
	txHeight := txIn.TxArray[0].BlockHeight
	c.logger.Info().Msgf("confirmation required: %d", txIn.ConfirmationRequired)
	currentHeight := int64(c.currentBlockHeight.Load())
	return (currentHeight - txHeight) >= txIn.ConfirmationRequired
}

func (c *Client) IsBlockScannerHealthy() bool {
	return c.blockScanner.IsHealthy()
}

func (c *Client) Stop() {
	c.blockScanner.Stop()
	c.tssKeySigner.Stop()
	close(c.stopchan)
	c.wg.Wait()
}

func (c *Client) getAsgardAddresses() ([]common.Address, error) {
	cache := c.asgardCache.Load()
	if cache != nil && time.Since(cache.FetchedAt) < constants.MayachainBlockTime {
		return cache.Addresses, nil
	}

	newAddresses, err := utxo.GetAsgardAddresses(c.cfg.ChainID, c.bridge)
	if err != nil {
		return nil, fmt.Errorf("fail to get asgards : %w", err)
	}

	if len(newAddresses) > 0 {
		if len(newAddresses) > MaxAsgardAddresses {
			startIdx := len(newAddresses) - MaxAsgardAddresses
			newAddresses = newAddresses[startIdx:]
		}

		c.asgardCache.Store(&utxo.AsgardCache{
			Addresses: newAddresses,
			FetchedAt: time.Now(),
		})
		return newAddresses, nil
	}

	if cache != nil {
		return cache.Addresses, nil
	}

	return []common.Address{}, nil
}

func (c *Client) isAsgardAddress(addressToCheck string) bool {
	addresses, err := c.getAsgardAddresses()
	if err != nil {
		c.logger.Err(err).Msgf("fail to get asgard addresses")
		return false
	}
	for _, addr := range addresses {
		if strings.EqualFold(addr.String(), addressToCheck) {
			return true
		}
	}
	return false
}

func (c *Client) getVaultSignerLock(vaultPubKey string) *sync.Mutex {
	c.signerLock.Lock()
	defer c.signerLock.Unlock()
	l, ok := c.vaultSignerLocks[vaultPubKey]
	if !ok {
		newLock := &sync.Mutex{}
		c.vaultSignerLocks[vaultPubKey] = newLock
		return newLock
	}
	return l
}

// consolidateUTXOs only required when there is a new block
func (c *Client) consolidateUTXOs() {
	defer func() {
		c.wg.Done()
		c.consolidateInProgress.Store(false)
	}()

	nodeStatus, err := c.bridge.FetchNodeStatus()
	if err != nil {
		c.logger.Err(err).Msg("fail to get node status")
		return
	}
	if nodeStatus != mtypes.NodeStatus_Active {
		c.logger.Info().Msgf("node is not active , doesn't need to consolidate utxos")
		return
	}
	vaults, err := c.bridge.GetAsgards()
	if err != nil {
		c.logger.Err(err).Msg("fail to get current asgards")
		return
	}
	utxosToSpend := c.getMaximumUtxosToSpend()
	for _, vault := range vaults {
		if !vault.Contains(c.nodePubKey) {
			// Not part of this vault , don't need to consolidate UTXOs for this Vault
			continue
		}
		// For ADA (ed25519 chain), use PubKeyEddsa for address derivation and UTXO lookup
		if vault.PubKeyEddsa.IsEmpty() {
			c.logger.Warn().Str("vault", vault.PubKey.String()).Msg("vault missing PubKeyEddsa, cannot consolidate ADA UTXOs")
			continue
		}
		// the amount used here doesn't matter , just to see whether there are more than 15 UTXO available or not
		utxos, err := c.getUtxoToSpend(vault.PubKeyEddsa, 10000)
		if err != nil {
			c.logger.Err(err).Msg("fail to get utxos to spend")
			continue
		}
		// doesn't have enough UTXOs , don't need to consolidate
		if int64(len(utxos)) < utxosToSpend {
			continue
		}
		total := uint64(0)
		for _, item := range utxos {
			total += item.Amount
		}
		addr, err := vault.PubKeyEddsa.GetAddress(common.ADAChain)
		if err != nil {
			c.logger.Err(err).Msgf("fail to get ADA address for pubkey:%s", vault.PubKeyEddsa)
			continue
		}

		txOutItem := stypes.TxOutItem{
			Chain:            common.ADAChain,
			ToAddress:        addr,
			VaultPubKey:      vault.PubKey,      // secp256k1 - vault identifier
			VaultPubKeyEddsa: vault.PubKeyEddsa, // ed25519 - for ADA address derivation
			Coins:            common.Coins{fromADAToMayachain(total)},
			Memo:             mem.NewConsolidateMemo().String(),
			MaxGas:           nil,
			GasRate:          int64(c.fees.MinFeeCoefficient),
		}
		height, err := c.bridge.GetBlockHeight()
		if err != nil {
			c.logger.Err(err).Msg("fail to get BASEChain block height")
			continue
		}
		// ignore checkpoint since there is no risk of double spend on consolidate
		rawTx, _, _, err := c.SignTx(txOutItem, height)
		if err != nil {
			c.logger.Err(err).Msg("fail to sign consolidate txout item")
			continue
		}
		txID, err := c.BroadcastTx(txOutItem, rawTx)
		if err != nil {
			c.logger.Err(err).Msg("fail to broadcast consolidate tx")
			continue
		}
		c.logger.Info().Msgf("broadcast consolidate tx successfully,hash:%s", txID)
	}
}

// getAllUtxos go through all the block meta in the local storage, it will spend all UTXOs in  block that might be evicted from local storage soon
// it also try to spend enough UTXOs that can add up to more than the given total
func (c *Client) getUtxoToSpend(pubKey common.PubKey, total uint64) (utxosToSpend []UtxoWithConfirmationCount, err error) {
	utxos, err := c.getUTXOs(MinUTXOConfirmation, MaxUTXOConfirmation, pubKey)
	if err != nil {
		return nil, fmt.Errorf("fail to get UTXOs: %w", err)
	}

	maxUtxosToSpend := c.getMaximumUtxosToSpend()
	var runningTotal uint64
	for _, utxo := range utxos {
		isSelfTx := c.isSelfTransaction(utxo.TxHash)
		if utxo.Confirmations == 0 {
			// pending tx that is still in mempool, only count yggdrasil send to itself or from asgard
			if !isSelfTx && !c.isAsgardAddress(utxo.Address) {
				continue
			}
		}

		isYggdrasil := c.isYggdrasil(pubKey)
		// when the utxo is signed by yggdrasil / asgard , even amount is less than DustThreshold
		// it is ok to spend it
		if utxo.Amount < MinTransactionValue && !isSelfTx && !isYggdrasil {
			continue
		}
		if isYggdrasil || utxo.Confirmations >= MinUTXOConfirmation || isSelfTx {
			utxosToSpend = append(utxosToSpend, utxo)
			runningTotal += utxo.Amount
		}
		// in the scenario that there are too many unspent utxos available, make sure it doesn't spend too much
		// as too much UTXO will cause huge pressure on TSS, also make sure it will spend at least maxUTXOsToSpend
		// so the UTXOs will be consolidated
		if int64(len(utxosToSpend)) >= maxUtxosToSpend && runningTotal >= total {
			break
		}
	}

	return
}

func (c *Client) getMaximumUtxosToSpend() int64 {
	const mimirMaxUTXOsToSpend = `MaxUTXOsToSpend`
	utxosToSpend, err := c.bridge.GetMimir(mimirMaxUTXOsToSpend)
	if err != nil {
		c.logger.Err(err).Msg("fail to get MaxUTXOsToSpend")
	}
	if utxosToSpend <= 0 {
		utxosToSpend = MaxUTXOsToSpend
	}
	return utxosToSpend
}

type UtxoWithConfirmationCount struct {
	cardanorpc.Utxo
	Confirmations uint64
}

func (c *Client) getUTXOs(minConfirm, maxConfirm uint64, pkey common.PubKey) (utxos []UtxoWithConfirmationCount, err error) {
	commonAddress, err := pkey.GetAddress(common.ADAChain)
	if err != nil {
		err = fmt.Errorf("fail to get ADA Address for pubkey(%s): %w", pkey, err)
		return
	}

	cardanoAddress := &cardano.Address{}
	if err = cardanoAddress.ParseBech32String(commonAddress.String(), c.network); err != nil {
		return
	}

	response, err := c.rpc.GetUtxosForAddress(&cardanorpc.GetUtxosForAddressIn{Address: *cardanoAddress})
	if err != nil {
		return
	}

	currentHeight := c.currentBlockHeight.Load()

	for _, u := range response {
		if u.Height == 0 {
			continue
		}
		confirmations := currentHeight - u.Height
		if confirmations < minConfirm || confirmations > maxConfirm {
			continue
		}
		utxos = append(utxos, UtxoWithConfirmationCount{Utxo: u, Confirmations: confirmations})
	}

	return
}

func (c *Client) isYggdrasil(key common.PubKey) bool {
	return key.Equals(c.nodePubKeyEddsa)
}

func (c *Client) commonPubKeyToED25519(commonPubKey common.PubKey) (pk ed25519.PublicKey, err error) {
	publicKey, err := cosmos.GetPubKeyFromBech32(cosmos.Bech32PubKeyTypeAccPub, string(commonPubKey))
	if err != nil {
		return
	}
	pk = publicKey.Bytes()
	return
}

func (c *Client) isSelfTransaction(txID string) bool {
	blockMetas, err := c.temporalStorage.GetBlockMetas()
	if err != nil {
		c.logger.Err(err).Msg("fail to get block metas")
		return false
	}
	for _, blockMeta := range blockMetas {
		for _, tx := range blockMeta.SelfTransactions {
			if strings.EqualFold(tx, txID) {
				c.logger.Debug().Msgf("%s is self transaction", txID)
				return true
			}
		}
	}
	return false
}

func (c *Client) calculateTxFee(tx stypes.TxOutItem, inputs int) uint64 {
	var fakeInputs []cardano.TransactionInput
	for i := 0; i < inputs; i++ {
		fakeInputs = append(fakeInputs, cardano.TransactionInput{
			Txid:  make([]byte, 32),
			Index: 1,
		})
	}
	txSubmission := &cardano.TxSubmission{
		Body: cardano.TxSubmissionBody{
			Inputs: cardano.WithCborTag[[]cardano.TransactionInput]{
				Tag:   int64(258), // CBOR tag 258 for set encoding
				Value: fakeInputs,
			},
			Outputs: []cardano.SubtypeOf[cardano.TransactionOutput]{
				{
					Subtype: &cardano.TransactionOutputG{
						Address: cardano.Address(make([]byte, 57)),
						Amount:  1,
					},
				},
				{
					Subtype: &cardano.TransactionOutputG{
						Address: cardano.Address(make([]byte, 57)),
						Amount:  1,
					},
				},
			},
			Fee: 1,
		},
		AlonzoEval: true,
	}

	if len(tx.Memo) != 0 {
		txSubmission.AuxiliaryData = &cardano.AuxData{
			Value: cardano.KVSlice{
				{K: "Tag", V: uint64(259)},
				{K: "Content", V: cardano.KVSlice{
					{K: 0, V: cardano.KVSlice{
						{K: 0, V: cardano.KVSlice{
							{K: cardano.MayaProtocolAuxKey, V: cardano.KVSlice{
								{K: "memo", V: Memo(tx.Memo).Split()},
							}},
						}},
					}},
				}},
			},
		}

		txSubmission.Body.AuxiliaryDataHash = make([]byte, 32)
	}

	txSubmission.Witness = cardano.TxSubmissionWitness{
		Signers: cardano.WithCborTag[[]cardano.TxSigner]{
			Tag: 258, // CBOR tag 258 for set encoding
			Value: []cardano.TxSigner{
				{
					Key:       make([]byte, 32),
					Signature: make([]byte, 64),
				},
			},
		},
	}

	signedTx, err := cbor.Marshal(txSubmission)
	if err != nil {
		return 0
	}

	// https://cexplorer.io/article/understanding-cardano-fees
	// fee = A + B * size(tx)
	// Add 1% buffer (minimum 500 lovelace) to account for address size estimation differences
	baseFee := c.fees.MinFeeConstant + c.fees.MinFeeCoefficient*uint64(len(signedTx))
	buffer := baseFee / 100
	if buffer < 500 {
		buffer = 500
	}
	return baseFee + buffer
}

// setNetworkFeeCache pre-calculates the canonical (size, rate) pair.
// It folds Cardano's linear fee constant into an effective per-byte rate.
func (c *Client) setNetworkFeeCache() {
	size := EstimateAverageTxSize
	feeTotal := c.fees.MinFeeConstant + c.fees.MinFeeCoefficient*size
	// Ceil division to avoid underestimating fee rate.
	rate := (feeTotal + size - 1) / size
	c.networkFeeSize.Store(size)
	c.networkFeeRate.Store(rate)
}

type Memo string

func (m Memo) Split() (splits []string) {
	remaining := m
	for {
		if len(remaining) > MaxMemoSegmentSize {
			next := remaining[:MaxMemoSegmentSize]
			splits = append(splits, string(next))
			remaining = remaining[MaxMemoSegmentSize:]
		} else {
			splits = append(splits, string(remaining))
			break
		}
	}
	return splits
}
