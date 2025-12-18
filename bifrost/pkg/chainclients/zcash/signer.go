package zcash

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/btcsuite/btcd/btcec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/hashicorp/go-multierror"

	stypes "gitlab.com/mayachain/mayanode/bifrost/mayaclient/types"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/utxo"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/zcash/rpc"
	"gitlab.com/mayachain/mayanode/bifrost/tss"
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	mem "gitlab.com/mayachain/mayanode/x/mayachain/memo"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

type (
	Sighash   []byte
	Sighashes [][]byte
)

// The constants are defined in client.go

func getZECPrivateKey(key cryptotypes.PrivKey) (*btcec.PrivateKey, error) {
	privateKey, _ := btcec.PrivKeyFromBytes(btcec.S256(), key.Bytes())
	return privateKey, nil
}

func (c *Client) getChainCfg() *zec.NetworkParams {
	cn := common.CurrentChainNetwork
	switch cn {
	case common.MockNet, common.TestNet:
		return &zec.RegtestNetParams
	case common.MainNet, common.StageNet:
		return &zec.MainNetParams
	}
	return nil
}

func (c *Client) getMaximumUtxosToSpend() int64 {
	const mimirMaxUTXOsToSpend = `MaxUTXOsToSpend`
	utxosToSpend, err := c.bridge.GetMimir(mimirMaxUTXOsToSpend)
	if err != nil {
		c.logger.Err(err).Msg("fail to get MaxUTXOsToSpend")
	}
	if utxosToSpend <= 0 {
		utxosToSpend = maxUTXOsToSpend
	}
	return utxosToSpend
}

// formatUtxoKey normalises txid:vout into lowercase keys shared by the pending/spent caches.
func formatUtxoKey(txID string, vout uint32) string {
	return fmt.Sprintf("%s:%d", strings.ToLower(txID), vout)
}

func (c *Client) recordPendingTxHeight(txID string, height int64) {
	if txID == "" || height <= 0 {
		return
	}
	lower := strings.ToLower(txID)
	c.pendingTxLock.Lock()
	c.pendingTxHeights[lower] = height
	c.pendingTxLock.Unlock()
}

func (c *Client) getPendingTxHeight(txID string) (int64, bool) {
	if txID == "" {
		return 0, false
	}
	lower := strings.ToLower(txID)
	c.pendingTxLock.RLock()
	height, ok := c.pendingTxHeights[lower]
	c.pendingTxLock.RUnlock()
	return height, ok
}

func (c *Client) clearPendingTxHeight(txID string) {
	if txID == "" {
		return
	}
	lower := strings.ToLower(txID)
	c.pendingTxLock.Lock()
	delete(c.pendingTxHeights, lower)
	c.pendingTxLock.Unlock()
}

func (c *Client) rebuildPendingTxIndex() {
	if c.temporalStorage == nil {
		return
	}
	blockMetas, err := c.temporalStorage.GetBlockMetas()
	if err != nil {
		c.logger.Err(err).Msg("fail to rebuild pending tx index")
		return
	}
	recovered := 0
	c.pendingTxLock.Lock()
	for k := range c.pendingTxHeights {
		delete(c.pendingTxHeights, k)
	}
	for _, meta := range blockMetas {
		for _, entry := range meta.PendingSpentUtxos {
			txID, _, ok := utxo.ParsePendingSpentEntry(entry)
			if !ok || txID == "" {
				continue
			}
			c.pendingTxHeights[txID] = meta.Height
			recovered++
		}
	}
	c.pendingTxLock.Unlock()
	if recovered > 0 {
		c.logger.Info().
			Int("pending_tx_count", recovered).
			Msg("restored pending reservations from block meta")
	}
}

func (c *Client) prunePendingTxHeights(minHeight int64) {
	if minHeight <= 0 {
		return
	}
	c.pendingTxLock.Lock()
	for txID, height := range c.pendingTxHeights {
		if height < minHeight {
			delete(c.pendingTxHeights, txID)
		}
	}
	c.pendingTxLock.Unlock()
}

// getUtxoToSpend selects UTXOs for a transaction without calculating fees
// This follows the same pattern as the Bitcoin client
func (c *Client) getUtxoToSpend(pubKey common.PubKey, amount cosmos.Uint) ([]rpc.Utxo, error) {
	maxUtxosToSpend := c.getMaximumUtxosToSpend()
	addr, err := pubKey.GetAddress(common.ZECChain)
	if err != nil {
		return nil, fmt.Errorf("fail to get address from pubkey: %w", err)
	}
	utxos, err := c.client.GetAddressUTXOs(addr.String())
	if err != nil {
		return nil, fmt.Errorf("fail to get UTXOs: %w", err)
	}

	c.logger.Info().
		Str("tag", "[ZEC-UTXO]").
		Str("address", addr.String()).
		Int64("max_utxos_to_spend", maxUtxosToSpend).
		Str("requested_amount", amount.String()).
		Int("available_utxos", len(utxos)).
		Msg("initialising UTXO selection")

	c.logger.Debug().
		Str("tag", "[ZEC-UTXO]").
		Str("address", addr.String()).
		Int("candidate_count", len(utxos)).
		Msg("fetched candidate UTXOs for spend selection")

	// sort & spend UTXO older to younger
	// The number of confirmations is (LastHeight - UTXO.Height) + 1
	lastHeight, err := c.getBlockHeight()
	if err != nil {
		return nil, fmt.Errorf("fail to get zec current block height: %w", err)
	}
	sort.SliceStable(utxos, func(i, j int) bool {
		iConfirmations := lastHeight - utxos[i].Height + 1
		jConfirmations := lastHeight - utxos[j].Height + 1
		if iConfirmations > jConfirmations {
			return true
		} else if iConfirmations < jConfirmations {
			return false
		}
		return utxos[i].Txid < utxos[j].Txid
	})

	var selectedUtxos []rpc.Utxo
	selectedUtxos = make([]rpc.Utxo, 0, len(utxos)) // pre-allocate slice capacity
	inputAmount := cosmos.ZeroUint()
	minUTXOAmt := c.chain.DustThreshold()

	for _, utxo := range utxos {
		isValidUTXO, _ := c.getValidUTXOAddress(utxo.Script)
		if !isValidUTXO {
			c.logger.Debug().
				Str("tag", "[ZEC-UTXO]").
				Str("txid", utxo.Txid).
				Uint32("vout", utxo.Vout).
				Msg("skipping UTXO due to invalid script")
			continue
		}

		utxoKey := formatUtxoKey(utxo.Txid, utxo.Vout)
		// Reserved UTXOs belong to an in-flight outbound; skip them until the tx commits.
		isPending, err := c.temporalStorage.IsUtxoPending(utxoKey)
		if err != nil {
			c.logger.Err(err).
				Str("tag", "[ZEC-UTXO]").
				Str("txid", utxo.Txid).
				Uint32("vout", utxo.Vout).
				Msg("unable to determine pending status for utxo")
			continue
		}
		if isPending {
			c.logger.Debug().
				Str("tag", "[ZEC-UTXO]").
				Str("txid", utxo.Txid).
				Uint32("vout", utxo.Vout).
				Msg("skipping utxo reserved by in-flight transaction")
			continue
		}

		isSelfTx, isSpentUtxo := c.isSelfTransactionAndSpentUtxo(utxo.Txid, utxo.Vout)
		if isSpentUtxo {
			c.logger.Debug().
				Str("tag", "[ZEC-UTXO]").
				Str("txid", utxo.Txid).
				Uint32("vout", utxo.Vout).
				Msg("skipping UTXO already marked spent")
			continue
		}

		itemConfirmations := lastHeight - utxo.Height + 1
		// Use all UTXOs sent from asgard, regardless of confirmations or dust threshold
		if itemConfirmations < MinUTXOConfirmation || cosmos.NewUint(uint64(utxo.Value)).LT(minUTXOAmt) {
			// confirm sender of the UTXO is from asgard in case of lost block meta
			if !isSelfTx {
				isSelfTx = c.isFromAsgard(utxo.Txid)
			}
			if !isSelfTx {
				continue
			}
		}

		// Add the current UTXO
		selectedUtxos = append(selectedUtxos, utxo)
		inputAmount = inputAmount.AddUint64(uint64(utxo.Value))
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Str("txid", utxo.Txid).
			Uint32("vout", utxo.Vout).
			Int("selected_count", len(selectedUtxos)).
			Str("running_input_amount", inputAmount.String()).
			Msg("selected UTXO for outbound spend")

		// in the scenario that there are too many unspent utxos available, make sure it doesn't spend too much
		// as too much UTXO will cause huge pressure on TSS, also make sure it will spend at least maxUTXOsToSpend
		// so the UTXOs will be consolidated
		if int64(len(selectedUtxos)) >= maxUtxosToSpend && inputAmount.GTE(amount) {
			c.logger.Info().
				Str("tag", "[ZEC-UTXO]").
				Int("selected_count", len(selectedUtxos)).
				Int64("max_utxos_to_spend", maxUtxosToSpend).
				Str("requested_amount", amount.String()).
				Str("selected_amount", inputAmount.String()).
				Msg("reached selection cap for outbound spend")
			break
		}
	}

	if len(selectedUtxos) == 0 {
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Str("address", addr.String()).
			Msg("no spendable UTXOs selected")
	} else {
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Str("address", addr.String()).
			Int("selected_count", len(selectedUtxos)).
			Str("total_selected_amount", inputAmount.String()).
			Msg("completed UTXO selection for spend")
	}

	return selectedUtxos, nil
}

func (c *Client) isSelfTransactionAndSpentUtxo(txID string, voutIndex uint32) (bool, bool) {
	utxoKey := formatUtxoKey(txID, voutIndex)
	isSpent, err := c.temporalStorage.IsUtxoSpent(utxoKey)
	if err != nil {
		c.logger.Err(err).Msg("fail to check spent utxo state")
	}
	bms, err := c.temporalStorage.GetBlockMetas()
	if err != nil {
		c.logger.Err(err).Msg("fail to get block metas")
		return false, isSpent
	}
	isSelf := false
	for _, bm := range bms {
		for _, tx := range bm.SelfTransactions {
			if strings.EqualFold(tx, txID) {
				c.logger.Debug().Msgf("%s is self transaction", txID)
				isSelf = true
				break
			}
		}
		if isSpent {
			if isSelf {
				break
			}
			continue
		}
		// Legacy compatibility: historic nodes persisted spent tracking inside block metas;
		// keep honouring that data until the old entries age out (pruner removes them after ~MaxReorgRescanBlocks).
		// TODO: Once that window fully expires (after MaxReorgRescanBlocks = 300 blocks) in production deployments we can drop this block-meta scan.
		for _, spentUtxo := range bm.SpentUtxos {
			if strings.EqualFold(utxoKey, spentUtxo) {
				c.logger.Debug().Msgf("%s is already spent utxo", utxoKey)
				isSpent = true
				break
			}
		}
		if isSelf && isSpent {
			break
		}
	}
	return isSelf, isSpent
}

// collectMempoolSpentUtxos builds a set of utxo keys currently spent by mempool transactions.
// This helps detect stale spent-cache entries for vins that are actually free to use.
func (c *Client) collectMempoolSpentUtxos() (map[string]struct{}, error) {
	mempoolTxIDs, err := c.client.GetRawMempool()
	if err != nil {
		return nil, fmt.Errorf("fail to get mempool txids: %w", err)
	}
	if len(mempoolTxIDs) == 0 {
		return nil, nil
	}

	verboseTxs, verboseErrs, err := c.client.BatchGetRawTransactionVerbose(mempoolTxIDs)
	if err != nil {
		return nil, fmt.Errorf("fail to get verbose mempool txs: %w", err)
	}

	spent := make(map[string]struct{})
	for idx, tx := range verboseTxs {
		if tx == nil {
			if len(verboseErrs) > idx && verboseErrs[idx] != nil {
				c.logger.Err(verboseErrs[idx]).Msg("fail to fetch mempool tx verbose data")
			}
			continue
		}
		for _, vin := range tx.Vin {
			if vin.IsCoinBase() {
				continue
			}
			spent[formatUtxoKey(vin.Txid, vin.Vout)] = struct{}{}
		}
	}

	return spent, nil
}

// vinsUnspent verifies checkpoint inputs against both the persisted spent cache and the
// current Zcashd view for the vault address.
// Return true if all the vins in PartialTx are unspent.
func (c *Client) vinsUnspent(pubKey common.PubKey, ptx zec.PartialTx) (bool, error) {
	addr, err := pubKey.GetAddress(common.ZECChain)
	if err != nil {
		return false, fmt.Errorf("fail to get address from vault pubkey: %w", err)
	}
	rpcUtxos, err := c.client.GetAddressUTXOs(addr.String())
	if err != nil {
		return false, fmt.Errorf("fail to get address utxos: %w", err)
	}
	onChainUnspentUtxos := make(map[string]struct{}, len(rpcUtxos))
	for _, utxo := range rpcUtxos {
		onChainUnspentUtxos[formatUtxoKey(utxo.Txid, utxo.Vout)] = struct{}{}
	}

	mempoolSpentUtxos, mempoolErr := c.collectMempoolSpentUtxos()
	if mempoolErr != nil {
		c.logger.Err(mempoolErr).Msg("fail to collect mempool spent utxos; falling back to spent cache only")
	}

	allUnspent := true
	for idx, input := range ptx.Inputs {
		utxoKey := formatUtxoKey(input.Txid, input.Vout)
		_, onChainUnspent := onChainUnspentUtxos[utxoKey]
		inMempoolSpent := false
		if mempoolSpentUtxos != nil {
			_, inMempoolSpent = mempoolSpentUtxos[utxoKey]
		}

		isSpent, err := c.temporalStorage.IsUtxoSpent(utxoKey)
		if err != nil {
			return false, fmt.Errorf("fail to check spent state for utxo %s: %w", utxoKey, err)
		}
		if isSpent {
			if onChainUnspent && !inMempoolSpent {
				c.logger.Warn().
					Int("input_index", idx).
					Str("utxo_key", utxoKey).
					Msg("checkpoint vin marked spent in cache but available on chain and not in mempool - treating as spent")
			} else {
				c.logger.Warn().
					Int("input_index", idx).
					Str("utxo_key", utxoKey).
					Bool("mempool_spent", inMempoolSpent).
					Msg("checkpoint vin is already marked spent")
			}
			allUnspent = false
			continue
		}
		if inMempoolSpent {
			// Node may still show the UTXO as unspent, mempool-spent should fail the vin
			c.logger.Warn().
				Int("input_index", idx).
				Str("utxo_key", utxoKey).
				Msg("checkpoint vin being spent by mempool")
			allUnspent = false
			continue
		}
		if !onChainUnspent {
			c.logger.Warn().
				Int("input_index", idx).
				Str("utxo_key", utxoKey).
				Msg("checkpoint vin missing from node unspent set")
			allUnspent = false
		}
	}
	return allUnspent, nil
}

func (c *Client) getBlockHeight() (int64, error) {
	height, err := c.client.GetLatestHeight()
	if err != nil {
		return 0, fmt.Errorf("fail to get latest block height: %w", err)
	}
	return height, nil
}

func (c *Client) getZECPaymentAmount(tx stypes.TxOutItem) cosmos.Uint {
	amtToPay := tx.Coins.GetCoin(common.ZECAsset).Amount

	// If MaxGas is specified, add it to the amount to make sure we have enough inputs
	if !tx.MaxGas.IsEmpty() {
		gasAmt := tx.MaxGas.ToCoins().GetCoin(common.ZECAsset).Amount
		amtToPay = amtToPay.Add(gasAmt)
	}

	return amtToPay
}

// SignTx builds and signs the outbound transaction. Returns the signed transaction, a
// serialized checkpoint on error, and an error.
func (c *Client) SignTx(tx stypes.TxOutItem, mayachainHeight int64) ([]byte, []byte, *stypes.TxInItem, error) {
	if !tx.Chain.Equals(common.ZECChain) {
		return nil, nil, nil, errors.New("not ZEC chain")
	}

	// skip outbounds without coins
	if tx.Coins.IsEmpty() {
		return nil, nil, nil, nil
	}

	// skip outbounds that have been signed
	if c.signerCacheManager.HasSigned(tx.CacheHash()) {
		return nil, nil, nil, fmt.Errorf("transaction(%+v), signed before , ignore", tx)
	}

	chainHeight, err := c.getBlockHeight()
	if err != nil { // fall back to the scanner height, thornode voter does not use height
		chainHeight = c.currentBlockHeight.Load()
	}

	var ptx zec.PartialTx
	var checkpoint []byte
	if len(tx.Checkpoint) > 0 {
		c.logger.Info().Msg("loading ZEC transaction from checkpoint")
		var initialPtx zec.PartialTx
		err = json.Unmarshal(tx.Checkpoint, &initialPtx)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to unmarshal ZEC checkpoint: %w", err)
		}

		// abort if any checkpoint VIN is spent
		c.logger.Info().Stringer("in_hash", tx.InHash).Msgf("verifying checkpoint vins")
		var unspent bool
		unspent, err = c.vinsUnspent(tx.VaultPubKey, initialPtx)
		if err != nil {
			return nil, tx.Checkpoint, nil, fmt.Errorf("fail to verify checkpoint vins: %w", err)
		}
		if !unspent {
			ptxID := hex.EncodeToString(initialPtx.Txid)
			c.logger.Warn().
				Stringer("in_hash", tx.InHash).
				Str("checkpoint_txid", ptxID).
				Msg("checkpoint inputs already spent; discarding checkpoint")
			if err = c.temporalStorage.DeletePendingTxUtxos(ptxID); err != nil {
				c.logger.Err(err).
					Str("checkpoint_txid", ptxID).
					Msg("fail to clear pending utxos for stale checkpoint")
			}
			// clear any lingering PendingSpentUtxos for this tx
			c.clearPendingTxHeight(ptxID)
			return nil, nil, nil, nil
		}
		var vaultPubKeyBytes []byte
		vaultPubKeyBytes, err = tx.VaultPubKey.Bytes()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("fail to get vault pubkey bytes: %w", err)
		}
		// re-run Rust build step to get sighashes from the checkpointed state
		ptx, err = zec.BuildPtx(vaultPubKeyBytes, initialPtx, c.getChainCfg().Net)
		if err != nil {
			return nil, tx.Checkpoint, nil, fmt.Errorf("rust build_ptx failed on checkpoint data: %w", err)
		}
		// keep ptx height aligned with our local reservation bookkeeping
		ptx.Height = uint32(chainHeight)
		checkpoint = tx.Checkpoint // Keep the existing checkpoint data for potential further retries
	} else {
		ptx, checkpoint, err = c.buildPtx(tx)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("fail to pay from ZEC vault '%s' to address '%s', coins: %s, memo: %s, error: %w", tx.VaultPubKey, tx.ToAddress, tx.Coins, tx.Memo, err)
		}
	}

	{ // debug logs
		c.logger.Debug().Msgf("ptx to sign: Height: %d, Fee: %d", ptx.Height, ptx.Fee)
		for i, input := range ptx.Inputs {
			c.logger.Debug().Msgf("ptx Input[%d]: %v", i, input)
		}
		for i, output := range ptx.Outputs {
			c.logger.Debug().Msgf("ptx Output[%d]: %v", i, output)
		}
	}
	if len(ptx.Outputs) < 1 || len(ptx.Outputs) > 2 {
		return nil, nil, nil, fmt.Errorf("invalid count of ptx outputs (1 or 2): %d", len(ptx.Outputs))
	}

	// buildPtx returns the calculated gas
	// this check is to ensure the calculated gas doesn't exceed TxOutItem.MaxGas
	gasCoins := tx.MaxGas.ToCoins()
	if len(gasCoins) > 0 && gasCoins[0].Asset.Equals(common.ZECAsset) && gasCoins[0].Amount.BigInt().Uint64() < ptx.Fee {
		return nil, checkpoint, nil, fmt.Errorf("gas fee must not exceed TxOutItem.MaxGas: %d", ptx.Fee)
	}

	var txBytes []byte
	txBytes, err = c.signPtx(ptx, tx, mayachainHeight)
	if err != nil {
		return nil, checkpoint, nil, fmt.Errorf("fail to sign partial txs: %w", err)
	}

	{ // debug logs
		c.logger.Debug().Msgf("ptx txid: %v", hex.EncodeToString(ptx.Txid))
		for i, sigHash := range ptx.Sighashes {
			c.logger.Debug().Msgf("ptx Sighashes[%d]: %s", i, hex.EncodeToString(sigHash))
		}
		c.logger.Debug().Msgf("ptx pyload: %v", hex.EncodeToString(txBytes))
	}

	// create the observation to be sent by the signer before broadcast
	amt := ptx.Outputs[0].Amount // the first output is the outbound amount
	gas := ptx.Fee
	var txIn *stypes.TxInItem
	sender, err := tx.VaultPubKey.GetAddress(tx.Chain)
	if err != nil {
		return txBytes, checkpoint, txIn, err
	}
	txID := strings.ToLower(hex.EncodeToString(ptx.Txid))
	txIn = stypes.NewTxInItem(
		chainHeight+1,
		txID,
		tx.Memo,
		sender.String(),
		tx.ToAddress.String(),
		common.NewCoins(
			common.NewCoin(c.chain.GetGasAsset(), cosmos.NewUint(amt)),
		),
		common.Gas(common.NewCoins(
			common.NewCoin(c.chain.GetGasAsset(), cosmos.NewUint(gas)),
		)),
		tx.VaultPubKey,
		"",
		"",
		nil,
	)

	return txBytes, checkpoint, txIn, err
}

// BroadcastTx will broadcast the given payload to ZEC chain
func (c *Client) BroadcastTx(txOut stypes.TxOutItem, payload []byte) (string, error) {
	height, err := c.getBlockHeight()
	if err != nil {
		return "", fmt.Errorf("fail to get block height: %w", err)
	}
	broadcastMeta, metaErr := c.temporalStorage.GetBlockMeta(height)
	if metaErr != nil {
		c.logger.Err(metaErr).Msgf("fail to get blockmeta for height: %d", height)
	}
	if broadcastMeta == nil {
		broadcastMeta = utxo.NewBlockMeta("", height, "")
	}
	defer func() {
		if saveErr := c.temporalStorage.SaveBlockMeta(height, broadcastMeta); saveErr != nil {
			c.logger.Err(saveErr).Msg("fail to save block metadata")
		}
	}()
	txId, broadcastErr := c.client.BroadcastRawTx(payload)
	if broadcastErr != nil && !strings.Contains(broadcastErr.Error(), "already in block chain") {
		c.logger.Error().
			Str("tag", "[ZEC-TX]").
			Str("tx_hex", truncateTxHex(payload)).
			Str("to_address", txOut.ToAddress.String()).
			Str("memo", txOut.Memo).
			Msg("broadcast to ZEC chain failed")
		return "", fmt.Errorf("fail to broadcast transaction to chain: %w", broadcastErr)
	}
	if txId == "" {
		var txIDErr error
		txId, txIDErr = c.client.GetRawTxID(payload)
		if txIDErr != nil {
			if broadcastErr != nil {
				return "", fmt.Errorf("fail to broadcast transaction to chain: %w (txid lookup: %v)", broadcastErr, txIDErr)
			}
			return "", fmt.Errorf("fail to broadcast transaction to chain: %w", txIDErr)
		}
	}
	broadcastMeta.AddSelfTransaction(txId)
	if broadcastErr != nil {
		c.logger.Info().Str("hash", txId).Msg("broadcast on ZEC chain by another node")
	} else {
		c.logger.Info().Str("hash", txId).Msg("broadcast to ZEC chain successfully")
	}

	lowerTxID := strings.ToLower(txId)

	reservationHeight, ok := c.getPendingTxHeight(lowerTxID)
	if !ok {
		var locateErr error
		reservationHeight, _, locateErr = c.temporalStorage.FindPendingTxHeight(lowerTxID)
		if locateErr != nil {
			c.logger.Err(locateErr).Str("txid", lowerTxID).Msg("fail to locate pending utxos for broadcast tx")
		} else if reservationHeight > 0 {
			c.recordPendingTxHeight(lowerTxID, reservationHeight)
		}
	}
	if reservationHeight > 0 {
		committed, commitErr := c.temporalStorage.CommitPendingTxSpends(reservationHeight, lowerTxID)
		if commitErr != nil {
			c.logger.Err(commitErr).
				Str("txid", lowerTxID).
				Int64("reservation_height", reservationHeight).
				Msg("fail to commit pending utxos for broadcast tx")
		} else {
			if len(committed) == 0 {
				c.logger.Warn().
					Str("txid", lowerTxID).
					Int64("reservation_height", reservationHeight).
					Msg("no pending utxos found for broadcast tx")
			} else {
				c.logger.Debug().
					Str("txid", lowerTxID).
					Int("utxo_count", len(committed)).
					Int64("reservation_height", reservationHeight).
					Msg("committed pending utxos for broadcast tx")
			}
			c.clearPendingTxHeight(lowerTxID)
		}
	} else {
		c.logger.Warn().Str("txid", lowerTxID).Msg("no reservation height found for broadcast tx")
	}

	if err := c.signerCacheManager.SetSigned(txOut.CacheHash(), txOut.CacheVault(c.GetChain()), txId); err != nil {
		c.logger.Err(err).Msgf("fail to mark tx out item (%+v) as signed", txOut)
	}
	return txId, nil
}

func truncateTxHex(payload []byte) string {
	const maxLen = 160
	hexStr := hex.EncodeToString(payload)
	if len(hexStr) <= maxLen {
		return hexStr
	}
	return hexStr[:maxLen] + "..."
}

// consolidateUTXOs only required when there is a new block
func (c *Client) consolidateUTXOs() {
	defer func() {
		c.wg.Done()
		c.consolidateInProgress.Store(false)
	}()
	var err error
	var nodeStatus types.NodeStatus
	nodeStatus, err = c.bridge.FetchNodeStatus()
	if err != nil {
		c.logger.Err(err).Msg("fail to get node status")
		return
	}
	if nodeStatus != types.NodeStatus_Active {
		c.logger.Info().Msgf("node is not active , doesn't need to consolidate utxos")
		return
	}
	memo := mem.NewConsolidateMemo().String()
	var vaults types.Vaults
	vaults, err = c.bridge.GetAsgards()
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
		var txOutItem stypes.TxOutItem
		var rawTx []byte
		signAndBroadcast := func() {
			vaultLock := c.GetVaultLock(vault.PubKey.String())
			if vaultLock == nil {
				c.logger.Error().Msgf("fail to get signer lock for vault pub key: %s", vault.PubKey)
				return
			}
			vaultLock.Lock()
			defer vaultLock.Unlock()

			var utxos []rpc.Utxo
			utxos, err = c.getUtxoToSpend(vault.PubKey, cosmos.ZeroUint())
			if err != nil {
				c.logger.Err(err).Msg("fail to get filtered utxos")
				return
			}

			if int64(len(utxos)) < utxosToSpend {
				c.logger.Debug().Msgf("no need to consolidate, utxo count: %d", len(utxos))
				return
			}
			c.logger.Debug().Msgf("starting consolidation, utxo count: %d", len(utxos))

			totalAmount := cosmos.ZeroUint()
			for _, item := range utxos {
				totalAmount = totalAmount.AddUint64(uint64(item.Value))
			}

			var vaultAddr common.Address
			vaultAddr, err = vault.PubKey.GetAddress(common.ZECChain)
			if err != nil {
				c.logger.Err(err).Msgf("fail to get ZEC address for pubkey:%s", vault.PubKey)
				return
			}

			maxFeeRate := zec.CalculateFeeWithMemo(uint64(utxosToSpend), 1, memo) // only 1 output in consolidate tx
			txOutItem = stypes.TxOutItem{
				Chain:       common.ZECChain,
				ToAddress:   vaultAddr,
				VaultPubKey: vault.PubKey,
				Coins: common.Coins{
					common.NewCoin(common.ZECAsset, totalAmount),
				},
				Memo:    memo,
				MaxGas:  nil,
				GasRate: int64(maxFeeRate),
			}

			if c.signerCacheManager.HasSigned(txOutItem.CacheHash()) {
				c.logger.Info().Msgf("transaction(%+v), signed before , ignore", txOutItem)
				return
			}

			var height int64
			height, err = c.bridge.GetBlockHeight()
			if err != nil {
				c.logger.Err(err).Msg("fail to get BASEChain block height")
				return
			}

			rawTx, _, _, err = c.SignTx(txOutItem, height)
			if err != nil {
				c.logger.Err(err).Msg("fail to sign consolidate txout item")
				return
			}

			var txID string
			txID, err = c.BroadcastTx(txOutItem, rawTx)
			if err != nil {
				c.logger.Err(err).Msg("fail to broadcast consolidate tx")
				return
			}
			c.logger.Info().Msgf("broadcast consolidate tx successful, hash: %s", txID)
		}

		signAndBroadcast()
	}
}

func (c *Client) signPtx(ptx zec.PartialTx, tx stypes.TxOutItem, mayachainHeight int64) ([]byte, error) {
	var err error
	if len(ptx.Sighashes) == 0 {
		return nil, errors.New("no sighashes")
	}

	// sign the sighashes
	var signatures [][]byte
	signatures, err = c.signPtxParallel(ptx, tx, mayachainHeight, true) // true = parallel
	if err != nil {
		return nil, errors.New("fail to sign ZEC sighash with TSS remote signer")
	}

	// Check if signatures is nil or empty
	if signatures == nil {
		return nil, errors.New("no signatures produced")
	}

	var pubKeyByts []byte
	pubKeyByts, err = tx.VaultPubKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("fail to get vault pubkey bytes from tx pub key:%s, err: %w", tx.VaultPubKey, err)
	}
	var txBytes []byte
	txBytes, err = zec.ApplySignatures(pubKeyByts, ptx, signatures, c.getChainCfg().Net)
	if err != nil {
		return nil, fmt.Errorf("fail to apply ZEC sighash signatures: %w", err)
	}

	// Log enough context to reconstruct the signed transaction if we later hit broadcast errors.
	var inputTotal uint64
	for _, in := range ptx.Inputs {
		inputTotal += in.Value
	}
	var outputTotal uint64
	for _, out := range ptx.Outputs {
		outputTotal += out.Amount
	}
	c.logger.Debug().
		Str("tag", "[ZEC-TX]").
		Str("tx_hex", truncateTxHex(txBytes)).
		Uint64("input_total", inputTotal).
		Uint64("transparent_output_total", outputTotal).
		Uint64("declared_fee", ptx.Fee).
		Msg("ZEC transaction signed and ready for broadcast")

	return txBytes, nil
}

func (c *Client) signPtxParallel(ptx zec.PartialTx, tx stypes.TxOutItem, mayachainHeight int64, parallel bool) ([][]byte, error) {
	wg := &sync.WaitGroup{}
	var utxoErr error
	// pre-allocate the signature slice with the correct size
	signatures := make([][]byte, len(ptx.Sighashes))

	// Use a mutex to protect concurrent access to signatures and utxoErr
	mu := &sync.Mutex{}

	sign := func(idx int, sigHash []byte) {
		if parallel {
			defer wg.Done()
		}
		signature, err := c.signSigHash(sigHash, tx, mayachainHeight)
		if err != nil {
			mu.Lock()
			utxoErr = multierror.Append(utxoErr, err)
			mu.Unlock()
			// do not assign to signatures[idx] if there's an error, it will remain nil
			return
		}

		// only assign valid non-nil signatures
		if signature != nil {
			// write signature to a pre-allocated slot
			signatures[idx] = signature
		}
	}

	for idx, sigHash := range ptx.Sighashes {
		if parallel {
			wg.Add(1)
			go sign(idx, sigHash)
		} else {
			sign(idx, sigHash)
		}
	}
	if parallel {
		wg.Wait()
	}

	// if any signing goroutine reported an error
	// return the (possibly partially nil) signatures and the error
	if utxoErr != nil {
		return signatures, utxoErr
	}

	// sanity check to ensure all signatures were produced
	for i, sig := range signatures {
		if sig == nil {
			return signatures, fmt.Errorf("signature for input %d was not generated (nil), last error: %w", i, utxoErr)
		}
	}

	return signatures, nil
}

func (c *Client) signSigHash(sigHash Sighash, tx stypes.TxOutItem, mayachainHeight int64) ([]byte, error) {
	signable := c.ksWrapper.GetSignable(tx.VaultPubKey)
	if signable == nil {
		return nil, fmt.Errorf("fail to get signable for vault pubkey: %s", tx.VaultPubKey.String())
	}
	signature, err := signable.Sign(sigHash)
	if err != nil {
		var keysignError tss.KeysignError
		if errors.As(err, &keysignError) {
			if len(keysignError.Blame.BlameNodes) == 0 {
				// TSS doesn't know which node to blame
				return nil, fmt.Errorf("fail to sign sigHash: %w", err)
			}

			// key sign error forward the keysign blame to mayachain
			var txID common.TxID
			txID, err = c.bridge.PostKeysignFailure(keysignError.Blame, mayachainHeight, tx.Memo, tx.Coins, tx.VaultPubKey)
			if err != nil {
				c.logger.Error().Err(err).Msg("fail to post keysign failure to mayachain")
				return nil, fmt.Errorf("fail to post keysign failure to MAYA Chain: %w", err)
			}
			c.logger.Info().Str("tx_id", txID.String()).Msgf("post keysign failure to mayachain")
		}
		return nil, fmt.Errorf("fail to sign tx input: %w", err)
	}

	// Remove redundant error check
	if signature == nil {
		return nil, errors.New("signature is nil after signing")
	}
	return signature.Serialize(), nil
}

// builds a partial Zcash transaction for signing
func (c *Client) buildPtx(tx stypes.TxOutItem) (zec.PartialTx, []byte, error) {
	// verify output address
	err := zec.ValidateAddress(tx.ToAddress.String(), c.getChainCfg().Net, common.LatestVersion)
	if err != nil {
		return zec.PartialTx{}, nil, fmt.Errorf("tx toAddress is invalid: %s, err: %w", tx.ToAddress, err)
	}

	// get vault pubk bytes
	vaultPubKeyBytes, err := tx.VaultPubKey.Bytes()
	if err != nil {
		return zec.PartialTx{}, nil, fmt.Errorf("fail to get vault pubkey bytes: %w", err)
	}

	// get expiry height
	zecHeight, err := c.getBlockHeight()
	if err != nil {
		return zec.PartialTx{}, nil, fmt.Errorf("fail to get signer ZEC last height: %w", err)
	}

	// get from address
	from, err := tx.VaultPubKey.GetAddress(common.ZECChain)
	if err != nil {
		return zec.PartialTx{}, nil, fmt.Errorf("fail to get zec address from tx vault pub key: %s, err: %w", tx.VaultPubKey, err)
	}

	getZecUtxos := func(rpcUtxos []rpc.Utxo) []zec.Utxo {
		utxos := make([]zec.Utxo, len(rpcUtxos))
		for i, utxo := range rpcUtxos {
			utxos[i] = zec.Utxo{
				Txid:   utxo.Txid,
				Height: uint32(utxo.Height),
				Value:  uint64(utxo.Value),
				Vout:   utxo.Vout,
				Script: utxo.Script,
			}
		}
		return utxos
	}

	// Get UTXOs to spend
	targetAmount := c.getZECPaymentAmount(tx)
	c.logger.Info().
		Str("tag", "[ZEC-UTXO]").
		Str("vault_pubkey", tx.VaultPubKey.String()).
		Str("target_amount", targetAmount.String()).
		Msg("starting UTXO selection for buildPtx")
	utxos, err := c.getUtxoToSpend(tx.VaultPubKey, targetAmount)
	if err != nil {
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Str("vault_pubkey", tx.VaultPubKey.String()).
			Err(err).
			Msg("UTXO selection failed")
		return zec.PartialTx{}, nil, fmt.Errorf("fail to get utxos to spend: %w", err)
	}
	if len(utxos) == 0 {
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Str("vault_pubkey", tx.VaultPubKey.String()).
			Msg("no UTXOs returned from selection")
		return zec.PartialTx{}, nil, errors.New("no utxo to spend found")
	}

	// Calculate total input amount
	totalInputAmount := cosmos.ZeroUint()
	reservedUtxoKeys := make([]string, 0, len(utxos))
	for _, utxo := range utxos {
		totalInputAmount = totalInputAmount.AddUint64(uint64(utxo.Value))
		reservedUtxoKeys = append(reservedUtxoKeys, formatUtxoKey(utxo.Txid, utxo.Vout))
	}

	// Calculate fee based on input/output count following ZIP-317
	fee := zec.CalculateFeeWithMemo(uint64(len(utxos)), 2, tx.Memo)

	// customer payment amount
	amountToCustomer := tx.Coins.GetCoin(common.ZECAsset).Amount

	var memo mem.Memo
	memo, err = mem.ParseMemo(common.LatestVersion, tx.Memo)
	if err != nil {
		c.logger.Error().Err(err).Msgf("fail to parse memo: %s", tx.Memo)
		return zec.PartialTx{}, nil, fmt.Errorf("fail to parse memo: %w", err)
	}

	c.logger.Debug().
		Str("tag", "[ZEC-UTXO]").
		Str("tx.Memo", tx.Memo).
		Stringer("total_input_amount", totalInputAmount).
		Stringer("tx.MaxGas", tx.MaxGas.ToCoins().GetCoin(common.ZECAsset).Amount).
		Int("utxo_count", len(utxos)).
		Uint64("fee_calculated", fee).
		Stringer("amount_to_customer", amountToCustomer).
		Msg("amount of selected UTXOs and calculated fee")

	// If maximum gas is specified, ensure we don't exceed it
	if !tx.MaxGas.IsEmpty() {
		maxGasCoin := tx.MaxGas.ToCoins().GetCoin(common.ZECAsset)
		// If our calculated fee exceeds max gas, cap it
		if fee > maxGasCoin.Amount.Uint64() {
			c.logger.Info().Msgf("max gas: %s, however estimated gas need %d", tx.MaxGas, fee)
			fee = maxGasCoin.Amount.Uint64()
		} else if fee < maxGasCoin.Amount.Uint64() && memo.GetType() == mem.TxMigrate {
			// If we use less gas than allocated, add the difference to the customer's payment
			gap := maxGasCoin.Amount.Uint64() - fee
			c.logger.Info().Msgf("max gas is: %s, however only: %d is required, gap: %d goes to the vault migrated to", tx.MaxGas, fee, gap)
			amountToCustomer = amountToCustomer.Add(cosmos.NewUint(gap))
		}
	} else if memo.GetType() == mem.TxYggdrasilReturn || memo.GetType() == mem.TxConsolidate {
		c.logger.Info().Msgf("yggdrasil return asset or consolidate tx, need gas: %d", fee)
		amountToCustomer = common.SafeSub(amountToCustomer, cosmos.NewUint(fee))
	}

	if totalInputAmount.LT(amountToCustomer.AddUint64(fee)) {
		return zec.PartialTx{}, nil, fmt.Errorf("total utxo amount (%s) is less than out amount (%s) + gas (%d) = (%s)", totalInputAmount, amountToCustomer, fee, amountToCustomer.AddUint64(fee))
	}

	// Calculate change
	change := uint64(0)
	if totalInputAmount.GT(amountToCustomer.AddUint64(fee)) {
		change = totalInputAmount.Sub(amountToCustomer).SubUint64(fee).BigInt().Uint64()
		c.logger.Info().
			Str("tag", "[ZEC-BUILD]").
			Uint64("change", change).
			Int("input_count", len(utxos)).
			Msg("change will be returned to vault")
	} else {
		c.logger.Info().
			Str("tag", "[ZEC-BUILD]").
			Int("input_count", len(utxos)).
			Msg("no change remains after funding customer and fee")
	}

	c.logger.Info().Msgf("total inputs: %d, to customer: %d, gas: %d, change: %d",
		totalInputAmount.Uint64(), amountToCustomer, fee, change)
	c.logger.Info().
		Str("tag", "[ZEC-UTXO]").
		Int("input_count", len(utxos)).
		Str("total_inputs", totalInputAmount.String()).
		Str("customer_amount", amountToCustomer.String()).
		Uint64("gas", fee).
		Uint64("change", change).
		Msg("calculated spend breakdown")

	// Create partial transaction
	ptx := zec.PartialTx{
		Height:       uint32(zecHeight),
		ExpiryHeight: 0, // never expires
		Inputs:       getZecUtxos(utxos),
		Fee:          fee,
		Outputs: []zec.Output{
			{
				Address: tx.ToAddress.String(),
				Amount:  amountToCustomer.BigInt().Uint64(),
				Memo:    tx.Memo,
			},
		},
	}

	// Add change output if needed
	if change > 0 {
		c.logger.Info().Msgf("send %d back to self", change)
		c.logger.Debug().
			Str("tag", "[ZEC-UTXO]").
			Uint64("change", change).
			Str("self_address", from.String()).
			Msg("creating change output")
		ptx.Outputs = append(ptx.Outputs, zec.Output{
			Address: from.String(),
			Amount:  change,
			Memo:    "",
		})
	}

	c.logger.Debug().Msgf("ZEC gas fee in ptx: %d for (inputs: %d, outputs: %d, memo len: %d)", ptx.Fee, len(ptx.Inputs), len(ptx.Outputs), len(ptx.Outputs[0].Memo))

	// serialize the initial ptx for the checkpoint
	checkpoint, err := json.Marshal(ptx)
	if err != nil {
		return zec.PartialTx{}, nil, fmt.Errorf("failed to marshal initial PartialTx for checkpoint: %w", err)
	}

	// call the Rust function to build the partial transaction
	ptx, err = zec.BuildPtx(vaultPubKeyBytes, ptx, c.getChainCfg().Net)
	if err != nil {
		return zec.PartialTx{}, checkpoint, fmt.Errorf("rust build_ptx failed: %w", err)
	}
	// Align with the Go-side height so pending/spent bookkeeping references a single block.
	ptx.Height = uint32(zecHeight)

	ptxID := hex.EncodeToString(ptx.Txid)
	c.logger.Info().Str("txid", ptxID).Int("num_sighashes", len(ptx.Sighashes)).Msg("Rust build_ptx successful")
	c.logger.Info().
		Str("tag", "[ZEC-UTXO]").
		Str("txid", ptxID).
		Int("input_count", len(ptx.Inputs)).
		Int("output_count", len(ptx.Outputs)).
		Msg("partial transaction ready for signing")

	// sanity check sighashes were populated
	if len(ptx.Sighashes) != len(ptx.Inputs) {
		return zec.PartialTx{}, checkpoint, fmt.Errorf("number of sighashes (%d) does not match number of inputs (%d)", len(ptx.Sighashes), len(ptx.Inputs))
	}

	// Record the txid->utxo mapping so later broadcasts can atomically finalise it.
	if err := c.temporalStorage.SavePendingTxUtxos(ptxID, reservedUtxoKeys, zecHeight); err != nil {
		c.logger.Err(err).Msg("fail to save pending spent utxos")
	} else {
		c.recordPendingTxHeight(ptxID, zecHeight)
	}

	return ptx, checkpoint, nil
}
