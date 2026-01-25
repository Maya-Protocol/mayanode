package utxo

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	lru "github.com/hashicorp/golang-lru"
	"github.com/rs/zerolog/log"
	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/util"
)

// -------------------------------------------------------------------------------------
// Config
// -------------------------------------------------------------------------------------

const (
	// TransactionFeeKey is the LevelDB key used to store the transaction fee of the most
	// recent signed transaction.
	// TODO: trailing "-" should be removed, will this cause issues with active bifrosts?
	TransactionFeeKey = "transactionfee-"

	// PrefixBlockMeta is the LevelDB key prefix used for storing BlockMeta. The height of
	// the block is appended for the final key.
	PrefixBlockMeta = "blockmeta-"

	// PrefixMempool is the LevelDB key prefix used for storing transactions in the
	// mempool. The hash of the transaction is appended for the final key.
	PrefixMempool = "mempool-"

	// PrefixObservedTx is the LevelDB key prefix used for storing observed transactions.
	// The hash of the transaction is appended for the final key.
	PrefixObservedTx = "observed-"

	// PrefixPendingTx is the LevelDB key prefix for reservation entries keyed by reservation id.
	PrefixPendingTx = "pendingtx-"

	// PrefixPendingUtxo is the LevelDB key prefix for reverse lookup of utxo -> reservation id.
	PrefixPendingUtxo = "pendingutxo-"

	// PrefixSpentUtxo is the LevelDB key prefix for tracking spent utxos.
	PrefixSpentUtxo = "spentutxo-"

	// PrefixSelfUtxo is the LevelDB key prefix for tracking self-change utxos that
	// only exist in the mempool.
	PrefixSelfUtxo = "selfutxo-"

	// PrefixPendingSelfUtxo is the LevelDB key prefix for pending self-change metadata
	// captured during buildPtx before a transaction is broadcast.
	PrefixPendingSelfUtxo = "pendingselfutxo-"
)

// -------------------------------------------------------------------------------------
// Types
// -------------------------------------------------------------------------------------

// PruneBlockMetaFunc defines a function type that is used to prune blocks from temporal
// storage. The function should return true if the block is eligible for pruning.
type PruneBlockMetaFunc func(meta *BlockMeta) bool

// TransactionFee represents the transaction fee on a UTXO chain.
type TransactionFee struct {
	// Fee is the transaction fee in the chain asset.
	Fee float64 `json:"fee"`

	// VSize is the estimated vbytes of the transaction. On chains with no concept of
	// transaction weight, this is simply the estimated byte size of the transaction.
	VSize int32 `json:"v_size"`
}

type pendingTxRecord struct {
	Height   int64    `json:"height"`
	UtxoKeys []string `json:"utxo_keys"`
}

type spentUtxoRecord struct {
	TxID   string `json:"tx_id,omitempty"`
	Height int64  `json:"height"`
}

// SelfTransactionOutput captures metadata for a self-change UTXO that has not yet
// confirmed on-chain.
type SelfTransactionOutput struct {
	UtxoKey string `json:"utxo_key"`
	TxID    string `json:"tx_id"`
	Vout    uint32 `json:"vout"`
	Address string `json:"address"`
	Value   int64  `json:"value"`
	Script  string `json:"script"`
	Height  int64  `json:"height"`
}

// -------------------------------------------------------------------------------------
// TemporalStorage
// -------------------------------------------------------------------------------------

// TemporalStorage provides persistent storage of block and transaction data over a
// window of recent time. This is used to track transactions we have sent, during re-org
// processing, and to ensure duplicate observations are not posted to Thorchain
// which could result in bond slash.
type TemporalStorage struct {
	db               *leveldb.DB
	mempoolTxIDCache *lru.Cache
}

func NewTemporalStorage(db *leveldb.DB, txidCacheSize int) (*TemporalStorage, error) {
	t := &TemporalStorage{db: db}

	if txidCacheSize > 0 {
		var err error
		t.mempoolTxIDCache, err = lru.New(txidCacheSize)
		if err != nil {
			log.Error().Err(err).Msg("failed to create mempool txid cache")
		}
	}

	return t, nil
}

// GetBlockMeta returns the BlockMeta at the provided height. Note that if the BlockMeta
// for the requested height is not found, we will return nil with nil error.
func (t *TemporalStorage) GetBlockMeta(height int64) (*BlockMeta, error) {
	key := t.getBlockMetaKey(height)
	exist, err := t.db.Has([]byte(key), nil)
	if err != nil {
		return nil, fmt.Errorf("fail to check whether block meta(%s) exist: %w", key, err)
	}
	if !exist {
		return nil, nil
	}
	v, err := t.db.Get([]byte(key), nil)
	if err != nil {
		return nil, fmt.Errorf("fail to get block meta(%s) from storage: %w", key, err)
	}
	var blockMeta BlockMeta
	if err := json.Unmarshal(v, &blockMeta); err != nil {
		return nil, fmt.Errorf("fail to unmarshal block meta from json: %w", err)
	}
	return &blockMeta, nil
}

// SaveBlockMeta will store the provided BlockMeta at the provided height.
func (t *TemporalStorage) SaveBlockMeta(height int64, blockMeta *BlockMeta) error {
	key := t.getBlockMetaKey(height)
	buf, err := json.Marshal(blockMeta)
	if err != nil {
		return fmt.Errorf("fail to marshal block meta to json: %w", err)
	}
	return t.db.Put([]byte(key), buf, nil)
}

// GetBlockMetas returns all the block metas in storage.
func (t *TemporalStorage) GetBlockMetas() ([]*BlockMeta, error) {
	blockMetas := make([]*BlockMeta, 0)
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixBlockMeta)), nil)
	defer iterator.Release()
	for ; iterator.Next(); iterator.Valid() {
		buf := iterator.Value()
		if len(buf) == 0 {
			continue
		}
		var blockMeta BlockMeta
		if err := json.Unmarshal(buf, &blockMeta); err != nil {
			return nil, fmt.Errorf("fail to unmarshal block meta: %w", err)
		}
		blockMetas = append(blockMetas, &blockMeta)
	}
	return blockMetas, nil
}

// PruneBlockMeta removes all BlockMetas that are older than the provided block height
// and pass the provided filter function. Consumers should provide a function for the
// filter to ensure there are no transactions in the mempool corresponding to the block.
func (t *TemporalStorage) PruneBlockMeta(height int64, filter PruneBlockMetaFunc) error {
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixBlockMeta)), nil)
	defer iterator.Release()
	targetToDelete := make([]string, 0)
	for ; iterator.Next(); iterator.Valid() {
		buf := iterator.Value()
		if len(buf) == 0 {
			continue
		}
		var blockMeta BlockMeta
		if err := json.Unmarshal(buf, &blockMeta); err != nil {
			return fmt.Errorf("fail to unmarshal block meta: %w", err)
		}

		if blockMeta.Height < height {
			if filter != nil && !filter(&blockMeta) {
				continue
			}
			targetToDelete = append(targetToDelete, t.getBlockMetaKey(blockMeta.Height))
		}
	}

	for _, key := range targetToDelete {
		if err := t.db.Delete([]byte(key), nil); err != nil {
			return fmt.Errorf("fail to delete block meta with key(%s) from storage: %w", key, err)
		}
	}
	return nil
}

// UpsertTransactionFee sets the latest transaction fee, overwriting any existing value.
func (t *TemporalStorage) UpsertTransactionFee(fee float64, vSize int32) error {
	transactionFee := TransactionFee{
		Fee:   fee,
		VSize: vSize,
	}
	buf, err := json.Marshal(transactionFee)
	if err != nil {
		return fmt.Errorf("fail to marshal transaction fee struct to json: %w", err)
	}
	return t.db.Put([]byte(TransactionFeeKey), buf, nil)
}

// GetTransactionFee returns the last transaction fee written to storage.
func (t *TemporalStorage) GetTransactionFee() (float64, int32, error) {
	buf, err := t.db.Get([]byte(TransactionFeeKey), nil)
	if err != nil {
		return 0.0, 0, fmt.Errorf("fail to get transaction fee from storage: %w", err)
	}
	var transactionFee TransactionFee
	if err := json.Unmarshal(buf, &transactionFee); err != nil {
		return 0.0, 0, fmt.Errorf("fail to unmarshal transaction fee: %w", err)
	}
	return transactionFee.Fee, transactionFee.VSize, nil
}

// TrackMempoolTx attempts to track the provided mempool txid. Returns true if the txid
// was successfully added, and false if the txid was already tracked or an error
// occurred during write.
func (t *TemporalStorage) TrackMempoolTx(txid string) (bool, error) {
	key := t.getMemPoolKey(txid)

	// first check the in memory id cache
	if t.mempoolTxIDCache != nil && t.mempoolTxIDCache.Contains(key) {
		return false, nil
	}

	exist, err := t.db.Has([]byte(key), nil)
	if err != nil {
		return exist, err
	}
	if exist {
		// update cache with existence
		if t.mempoolTxIDCache != nil {
			t.mempoolTxIDCache.Add(key, nil)
		}

		return false, nil
	}
	err = t.db.Put([]byte(key), []byte(txid), nil)

	// if successful, add to cache
	if err == nil && t.mempoolTxIDCache != nil {
		t.mempoolTxIDCache.Add(key, nil)
	}

	return true, err
}

// PruneMempoolTx removes tracked mempool txids that match the provided filter.
// The filter should return true when the txid should be deleted.
func (t *TemporalStorage) PruneMempoolTx(filter func(txid string) bool) error {
	if filter == nil {
		return nil
	}

	iter := t.db.NewIterator(util.BytesPrefix([]byte(PrefixMempool)), nil)
	defer iter.Release()

	for iter.Next() {
		key := string(iter.Key()) // format: mempool-<txid>
		txid := strings.TrimPrefix(key, PrefixMempool)
		if txid == "" {
			continue
		}
		if !filter(txid) {
			continue
		}
		if err := t.db.Delete([]byte(key), nil); err != nil {
			return fmt.Errorf("fail to delete mempool tx %s: %w", txid, err)
		}
		if t.mempoolTxIDCache != nil {
			t.mempoolTxIDCache.Remove(key)
		}
	}
	return iter.Error()
}

// SavePendingTxUtxos records the provided utxos as reserved inputs for the given txid.
func (t *TemporalStorage) SavePendingTxUtxos(txID string, utxoKeys []string, height int64) error {
	if len(utxoKeys) == 0 {
		return t.DeletePendingTxUtxos(txID)
	}
	if txID == "" {
		return fmt.Errorf("reservation key cannot be empty")
	}
	lowerTxID := strings.ToLower(txID)
	keys, err := normalizeUtxoKeys(utxoKeys)
	if err != nil {
		return err
	}

	record := pendingTxRecord{
		Height:   height,
		UtxoKeys: keys,
	}
	buf, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("fail to marshal pending reservation: %w", err)
	}

	existing, err := t.loadPendingTx(lowerTxID)
	if err != nil {
		return err
	}

	batch := new(leveldb.Batch)
	t.enqueuePendingDeletion(batch, lowerTxID, existing)
	batch.Put([]byte(t.getPendingTxKey(lowerTxID)), buf)
	for _, key := range keys {
		batch.Put([]byte(t.getPendingUtxoKey(key)), []byte(lowerTxID))
	}
	if err := t.db.Write(batch, nil); err != nil {
		return fmt.Errorf("fail to persist pending utxos: %w", err)
	}

	log.Debug().
		Str("module", "temporal_storage").
		Str("reservation_key", lowerTxID).
		Int("utxo_count", len(keys)).
		Int64("height", height).
		Msg("saved pending utxos")
	t.logPendingState("after_save")
	return nil
}

// CommitPendingTxSpends moves any pending utxos for the tx into the spent set.
func (t *TemporalStorage) CommitPendingTxSpends(txID string) ([]string, int64, error) {
	if txID == "" {
		return nil, 0, nil
	}
	lowerTxID := strings.ToLower(txID)
	record, err := t.loadPendingTx(lowerTxID)
	if err != nil {
		return nil, 0, err
	}
	if record == nil {
		return nil, 0, nil
	}
	spendHeight := record.Height

	batch := new(leveldb.Batch)
	t.enqueuePendingDeletion(batch, lowerTxID, record)
	for _, key := range record.UtxoKeys {
		spent := spentUtxoRecord{
			TxID:   lowerTxID,
			Height: spendHeight,
		}
		buf, marshalErr := json.Marshal(spent)
		if marshalErr != nil {
			return nil, 0, fmt.Errorf("fail to marshal spent utxo record: %w", marshalErr)
		}
		batch.Put([]byte(t.getSpentUtxoKey(key)), buf)
	}
	if err := t.db.Write(batch, nil); err != nil {
		return nil, 0, fmt.Errorf("fail to commit pending utxos: %w", err)
	}

	log.Debug().
		Str("module", "temporal_storage").
		Str("reservation_key", lowerTxID).
		Int("utxo_count", len(record.UtxoKeys)).
		Int64("height", spendHeight).
		Msg("committed pending utxos")
	t.logPendingState("after_commit")
	return record.UtxoKeys, spendHeight, nil
}

// DeletePendingTxUtxos removes the cached pending utxos for the provided txid.
func (t *TemporalStorage) DeletePendingTxUtxos(txID string) error {
	if txID == "" {
		return nil
	}
	lowerTxID := strings.ToLower(txID)
	record, err := t.loadPendingTx(lowerTxID)
	if err != nil || record == nil {
		if err != nil {
			return err
		}
		log.Debug().
			Str("module", "temporal_storage").
			Str("reservation_key", lowerTxID).
			Msg("no pending utxos matched for deletion")
		return nil
	}

	batch := new(leveldb.Batch)
	t.enqueuePendingDeletion(batch, lowerTxID, record)
	if err := t.db.Write(batch, nil); err != nil {
		return fmt.Errorf("fail to delete pending utxos for tx %s: %w", txID, err)
	}
	log.Debug().
		Str("module", "temporal_storage").
		Str("reservation_key", lowerTxID).
		Int("utxo_count", len(record.UtxoKeys)).
		Msg("deleted pending utxos")
	t.logPendingState("after_delete")
	return nil
}

// FindPendingTxHeight returns the block height and utxo keys tracked for the tx.
func (t *TemporalStorage) FindPendingTxHeight(txID string) (int64, []string, error) {
	if txID == "" {
		return 0, nil, nil
	}
	record, err := t.loadPendingTx(strings.ToLower(txID))
	if err != nil || record == nil {
		return 0, nil, err
	}
	return record.Height, cloneUtxoKeys(record.UtxoKeys), nil
}

func (t *TemporalStorage) logPendingState(context string) {
	_ = t.ForEachPendingTx(func(txID string, height int64, keys []string) error {
		log.Debug().
			Str("module", "temporal_storage").
			Str("context", context).
			Str("reservation_key", txID).
			Int64("height", height).
			Int("pending_count", len(keys)).
			Str("pending_keys", strings.Join(keys, ",")).
			Msg("pending utxo state")
		return nil
	})
}

// IsUtxoPending returns true if the provided utxo key is currently reserved by an in-flight tx.
func (t *TemporalStorage) IsUtxoPending(utxoKey string) (bool, error) {
	if utxoKey == "" {
		return false, nil
	}
	normalized, err := normalizeSingleUtxoKey(utxoKey)
	if err != nil {
		return false, err
	}
	exist, err := t.db.Has([]byte(t.getPendingUtxoKey(normalized)), nil)
	if err != nil {
		return false, fmt.Errorf("fail to check pending utxo state: %w", err)
	}
	return exist, nil
}

// IsUtxoSpent returns true if the provided utxo key has been marked spent.
func (t *TemporalStorage) IsUtxoSpent(utxoKey string) (bool, error) {
	if utxoKey == "" {
		return false, nil
	}
	normalized, err := normalizeSingleUtxoKey(utxoKey)
	if err != nil {
		return false, err
	}
	exist, err := t.db.Has([]byte(t.getSpentUtxoKey(normalized)), nil)
	if err != nil {
		return false, fmt.Errorf("fail to check spent utxo state: %w", err)
	}
	return exist, nil
}

// SaveSelfUtxos persists the provided self-change utxos for zero-conf reuse.
func (t *TemporalStorage) SaveSelfUtxos(outputs []SelfTransactionOutput) error {
	if len(outputs) == 0 {
		return nil
	}
	batch := new(leveldb.Batch)
	for _, out := range outputs {
		if out.UtxoKey == "" || out.TxID == "" {
			continue
		}
		normalized, err := normalizeSingleUtxoKey(out.UtxoKey)
		if err != nil {
			return err
		}
		out.UtxoKey = normalized
		buf, err := json.Marshal(out)
		if err != nil {
			return fmt.Errorf("fail to marshal self utxo: %w", err)
		}
		batch.Put([]byte(t.getSelfUtxoKey(normalized)), buf)
	}
	return t.db.Write(batch, nil)
}

// DeleteSelfUtxo removes the cached self-change utxo.
func (t *TemporalStorage) DeleteSelfUtxo(utxoKey string) error {
	if utxoKey == "" {
		return nil
	}
	normalized, err := normalizeSingleUtxoKey(utxoKey)
	if err != nil {
		return err
	}
	return t.db.Delete([]byte(t.getSelfUtxoKey(normalized)), nil)
}

// GetSelfUtxos returns all tracked self-change utxos.
func (t *TemporalStorage) GetSelfUtxos() ([]SelfTransactionOutput, error) {
	results := make([]SelfTransactionOutput, 0)
	err := t.ForEachSelfUtxo(func(out SelfTransactionOutput) error {
		results = append(results, out)
		return nil
	})
	return results, err
}

// ForEachSelfUtxo calls fn for every tracked self-change utxo.
func (t *TemporalStorage) ForEachSelfUtxo(fn func(out SelfTransactionOutput) error) error {
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixSelfUtxo)), nil)
	defer iterator.Release()
	for ; iterator.Next(); iterator.Valid() {
		buf := iterator.Value()
		if len(buf) == 0 {
			continue
		}
		var record SelfTransactionOutput
		if err := json.Unmarshal(buf, &record); err != nil {
			return fmt.Errorf("fail to unmarshal self utxo: %w", err)
		}
		if err := fn(record); err != nil {
			return err
		}
	}
	return iterator.Error()
}

// PruneSelfUtxos removes zero-conf records that are older than the cutoff height.
func (t *TemporalStorage) PruneSelfUtxos(cutoffHeight int64) error {
	if cutoffHeight <= 0 {
		return nil
	}
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixSelfUtxo)), nil)
	defer iterator.Release()
	batch := new(leveldb.Batch)
	for ; iterator.Next(); iterator.Valid() {
		buf := iterator.Value()
		if len(buf) == 0 {
			continue
		}
		var record SelfTransactionOutput
		if err := json.Unmarshal(buf, &record); err != nil {
			return fmt.Errorf("fail to unmarshal self utxo: %w", err)
		}
		if record.Height > 0 && record.Height < cutoffHeight {
			batch.Delete(iterator.Key())
		}
	}
	if batch.Len() == 0 {
		return nil
	}
	return t.db.Write(batch, nil)
}

// SavePendingSelfChange records change outputs keyed by txid before the tx is broadcast.
func (t *TemporalStorage) SavePendingSelfChange(txID string, outputs []SelfTransactionOutput) error {
	if txID == "" {
		return nil
	}
	lowerTxID := strings.ToLower(txID)
	if len(outputs) == 0 {
		return t.DeletePendingSelfChange(lowerTxID)
	}
	normalized := make([]SelfTransactionOutput, 0, len(outputs))
	for _, out := range outputs {
		copied := out
		if copied.UtxoKey != "" {
			key, err := normalizeSingleUtxoKey(copied.UtxoKey)
			if err != nil {
				return err
			}
			copied.UtxoKey = key
		}
		normalized = append(normalized, copied)
	}

	buf, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("fail to marshal pending self change: %w", err)
	}
	return t.db.Put([]byte(t.getPendingSelfChangeKey(lowerTxID)), buf, nil)
}

// GetPendingSelfChange returns any cached change metadata for the txid.
func (t *TemporalStorage) GetPendingSelfChange(txID string) ([]SelfTransactionOutput, error) {
	if txID == "" {
		return nil, nil
	}
	lowerTxID := strings.ToLower(txID)
	exist, err := t.db.Has([]byte(t.getPendingSelfChangeKey(lowerTxID)), nil)
	if err != nil {
		return nil, fmt.Errorf("fail to check pending self change: %w", err)
	}
	if !exist {
		return nil, nil
	}
	buf, err := t.db.Get([]byte(t.getPendingSelfChangeKey(lowerTxID)), nil)
	if err != nil {
		return nil, fmt.Errorf("fail to load pending self change: %w", err)
	}
	var outputs []SelfTransactionOutput
	if err := json.Unmarshal(buf, &outputs); err != nil {
		return nil, fmt.Errorf("fail to unmarshal pending self change: %w", err)
	}
	return outputs, nil
}

// DeletePendingSelfChange removes cached change metadata for the txid.
func (t *TemporalStorage) DeletePendingSelfChange(txID string) error {
	if txID == "" {
		return nil
	}
	return t.db.Delete([]byte(t.getPendingSelfChangeKey(strings.ToLower(txID))), nil)
}

// UntrackMempoolTx untracks the provided mempool txid.
func (t *TemporalStorage) UntrackMempoolTx(txid string) error {
	key := t.getMemPoolKey(txid)
	err := t.db.Delete([]byte(key), nil)

	// if successful, remove from cache
	if err == nil && t.mempoolTxIDCache != nil {
		t.mempoolTxIDCache.Remove(key)
	}

	return err
}

// TrackObservedTx stores an observed txid along with the block height at which it was
// seen. Returns true if the txid was newly added.
func (t *TemporalStorage) TrackObservedTx(txid string, height int64) (bool, error) {
	key := t.getObservedTxKey(txid)
	exist, err := t.db.Has([]byte(key), nil)
	if err != nil {
		return exist, err
	}
	if exist {
		return false, nil
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(height))
	return true, t.db.Put([]byte(key), buf, nil)
}

// UntrackObservedTx untracks the provided observed txid.
func (t *TemporalStorage) UntrackObservedTx(txid string) error {
	key := t.getObservedTxKey(txid)
	return t.db.Delete([]byte(key), nil)
}

// PruneObservedTxBeforeHeight removes observed tx records that were stored at or before
// the provided height.
func (t *TemporalStorage) PruneObservedTxBeforeHeight(height int64) error {
	iter := t.db.NewIterator(util.BytesPrefix([]byte(PrefixObservedTx)), nil)
	defer iter.Release()

	for iter.Next() {
		val := iter.Value()
		if len(val) != 8 {
			continue
		}
		h := int64(binary.BigEndian.Uint64(val))
		if h <= height {
			if err := t.db.Delete(iter.Key(), nil); err != nil {
				return err
			}
		}
	}
	return iter.Error()
}

// MigrateLegacyObservedTxHeights upgrades legacy observed-tx entries that stored the txid
// itself as the value into the new height-tracking format (8-byte big-endian height).
//
// Height resolution:
//   - If the txid is present in any stored BlockMeta, use the (highest) block height.
//   - Otherwise, assign currentHeight so the entry ages out after MaxReorgRescanBlocks.
//
// TODO: remove on next release (V127+ // feature/dash-scanner-instantlock-chainlock)
func (t *TemporalStorage) MigrateLegacyObservedTxHeights(currentHeight int64) (int, error) {
	if currentHeight <= 0 {
		return 0, fmt.Errorf("currentHeight must be > 0 (got %d)", currentHeight)
	}

	txHeights := make(map[string]int64)
	bmIter := t.db.NewIterator(util.BytesPrefix([]byte(PrefixBlockMeta)), nil)
	defer bmIter.Release()
	for bmIter.Next() {
		buf := bmIter.Value()
		if len(buf) == 0 {
			continue
		}
		var blockMeta BlockMeta
		if err := json.Unmarshal(buf, &blockMeta); err != nil {
			log.Warn().Err(err).Str("key", string(bmIter.Key())).Msg("skip invalid block meta during observed-tx migration")
			continue
		}
		height := blockMeta.Height
		for _, txid := range blockMeta.SelfTransactions {
			lower := strings.ToLower(txid)
			if prev, ok := txHeights[lower]; !ok || height > prev {
				txHeights[lower] = height
			}
		}
		for _, txid := range blockMeta.CustomerTransactions {
			lower := strings.ToLower(txid)
			if prev, ok := txHeights[lower]; !ok || height > prev {
				txHeights[lower] = height
			}
		}
	}
	if err := bmIter.Error(); err != nil {
		return 0, fmt.Errorf("fail to iterate block metas for observed-tx migration: %w", err)
	}

	observedIter := t.db.NewIterator(util.BytesPrefix([]byte(PrefixObservedTx)), nil)
	defer observedIter.Release()

	var migrated int
	batch := new(leveldb.Batch)

	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		if err := t.db.Write(batch, nil); err != nil {
			return err
		}
		batch.Reset()
		return nil
	}

	for observedIter.Next() {
		val := observedIter.Value()
		if len(val) == 8 {
			continue
		}
		key := string(observedIter.Key())
		txid := strings.TrimPrefix(key, PrefixObservedTx)
		if txid == "" {
			continue
		}
		h, ok := txHeights[strings.ToLower(txid)]
		if !ok {
			h = currentHeight
		}
		buf := make([]byte, 8)
		binary.BigEndian.PutUint64(buf, uint64(h))
		batch.Put(append([]byte(nil), observedIter.Key()...), buf)
		migrated++
		if batch.Len() >= 1000 {
			if err := flush(); err != nil {
				return migrated, fmt.Errorf("fail to write observed-tx migration batch: %w", err)
			}
		}
	}
	if err := observedIter.Error(); err != nil {
		return migrated, fmt.Errorf("fail to iterate observed tx entries for migration: %w", err)
	}
	if err := flush(); err != nil {
		return migrated, fmt.Errorf("fail to write observed-tx migration batch: %w", err)
	}
	return migrated, nil
}

// ForEachPendingTx calls fn for every pending reservation stored in LevelDB.
func (t *TemporalStorage) ForEachPendingTx(fn func(txID string, height int64, utxoKeys []string) error) error {
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixPendingTx)), nil)
	defer iterator.Release()
	for ; iterator.Next(); iterator.Valid() {
		var record pendingTxRecord
		if err := json.Unmarshal(iterator.Value(), &record); err != nil {
			return fmt.Errorf("fail to unmarshal pending reservation: %w", err)
		}
		txID := strings.TrimPrefix(string(iterator.Key()), PrefixPendingTx)
		if err := fn(txID, record.Height, cloneUtxoKeys(record.UtxoKeys)); err != nil {
			return err
		}
	}
	return iterator.Error()
}

// PrunePendingTxUtxos removes reservations recorded before the cutoff height.
func (t *TemporalStorage) PrunePendingTxUtxos(cutoffHeight int64) error {
	if cutoffHeight <= 0 {
		return nil
	}
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixPendingTx)), nil)
	defer iterator.Release()

	batch := new(leveldb.Batch)
	var trimmed int
	for ; iterator.Next(); iterator.Valid() {
		var record pendingTxRecord
		if err := json.Unmarshal(iterator.Value(), &record); err != nil {
			return fmt.Errorf("fail to unmarshal pending reservation: %w", err)
		}
		if record.Height >= cutoffHeight {
			continue
		}
		txID := strings.TrimPrefix(string(iterator.Key()), PrefixPendingTx)
		lowerTxID := strings.ToLower(txID)
		t.enqueuePendingDeletion(batch, lowerTxID, &record)
		trimmed++
	}
	if batch.Len() == 0 {
		return iterator.Error()
	}
	if err := t.db.Write(batch, nil); err != nil {
		return fmt.Errorf("fail to prune pending tx reservations: %w", err)
	}
	log.Warn().
		Str("module", "temporal_storage").
		Int("pending_reservations", trimmed).
		Int64("cutoff_height", cutoffHeight).
		Msg("pruned stale pending reservations")
	return iterator.Error()
}

// PruneSpentUtxos removes spent markers recorded before the cutoff height.
func (t *TemporalStorage) PruneSpentUtxos(cutoffHeight int64) error {
	if cutoffHeight <= 0 {
		return nil
	}
	iterator := t.db.NewIterator(util.BytesPrefix([]byte(PrefixSpentUtxo)), nil)
	defer iterator.Release()

	batch := new(leveldb.Batch)
	var trimmed int
	for ; iterator.Next(); iterator.Valid() {
		var record spentUtxoRecord
		if err := json.Unmarshal(iterator.Value(), &record); err != nil {
			return fmt.Errorf("fail to unmarshal spent utxo record: %w", err)
		}
		if record.Height >= cutoffHeight {
			continue
		}
		batch.Delete(iterator.Key())
		trimmed++
	}
	if batch.Len() == 0 {
		return iterator.Error()
	}
	if err := t.db.Write(batch, nil); err != nil {
		return fmt.Errorf("fail to prune spent utxos: %w", err)
	}
	log.Debug().
		Str("module", "temporal_storage").
		Int("spent_utxos", trimmed).
		Int64("cutoff_height", cutoffHeight).
		Msg("pruned spent utxo markers")
	return iterator.Error()
}

func (t *TemporalStorage) getBlockMetaKey(height int64) string {
	return fmt.Sprintf(PrefixBlockMeta+"%d", height)
}

func (t *TemporalStorage) getMemPoolKey(txid string) string {
	return PrefixMempool + txid
}

func (t *TemporalStorage) getObservedTxKey(txid string) string {
	return PrefixObservedTx + txid
}

func (t *TemporalStorage) getPendingTxKey(txID string) string {
	return PrefixPendingTx + strings.ToLower(txID)
}

func (t *TemporalStorage) getPendingUtxoKey(utxoKey string) string {
	return PrefixPendingUtxo + strings.ToLower(utxoKey)
}

func (t *TemporalStorage) getSpentUtxoKey(utxoKey string) string {
	return PrefixSpentUtxo + strings.ToLower(utxoKey)
}

func (t *TemporalStorage) getSelfUtxoKey(utxoKey string) string {
	return PrefixSelfUtxo + strings.ToLower(utxoKey)
}

func (t *TemporalStorage) getPendingSelfChangeKey(txID string) string {
	return PrefixPendingSelfUtxo + strings.ToLower(txID)
}

func (t *TemporalStorage) getOrCreateBlockMeta(height int64) (*BlockMeta, error) {
	blockMeta, err := t.GetBlockMeta(height)
	if err != nil {
		return nil, err
	}
	if blockMeta == nil {
		blockMeta = NewBlockMeta("", height, "")
	}
	return blockMeta, nil
}

func splitUtxoKey(utxoKey string) (string, uint32, error) {
	parts := strings.Split(utxoKey, ":")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("invalid utxo key: %s", utxoKey)
	}
	index, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return "", 0, fmt.Errorf("invalid utxo key %s: %w", utxoKey, err)
	}
	return strings.ToLower(parts[0]), uint32(index), nil
}

func normalizeUtxoKeys(utxoKeys []string) ([]string, error) {
	norm := make([]string, 0, len(utxoKeys))
	seen := make(map[string]struct{}, len(utxoKeys))
	for _, key := range utxoKeys {
		normalized, err := normalizeSingleUtxoKey(key)
		if err != nil {
			return nil, err
		}
		if _, exist := seen[normalized]; exist {
			continue
		}
		seen[normalized] = struct{}{}
		norm = append(norm, normalized)
	}
	return norm, nil
}

func normalizeSingleUtxoKey(utxoKey string) (string, error) {
	if utxoKey == "" {
		return "", fmt.Errorf("utxo key cannot be empty")
	}
	lower := strings.ToLower(utxoKey)
	if _, _, err := splitUtxoKey(lower); err != nil {
		return "", err
	}
	return lower, nil
}

func cloneUtxoKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	cloned := make([]string, len(keys))
	copy(cloned, keys)
	return cloned
}

func (t *TemporalStorage) loadPendingTx(lowerTxID string) (*pendingTxRecord, error) {
	key := []byte(t.getPendingTxKey(lowerTxID))
	value, err := t.db.Get(key, nil)
	if err != nil {
		if errors.Is(err, leveldb.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("fail to load pending tx %s: %w", lowerTxID, err)
	}
	var record pendingTxRecord
	if err := json.Unmarshal(value, &record); err != nil {
		return nil, fmt.Errorf("fail to unmarshal pending tx %s: %w", lowerTxID, err)
	}
	return &record, nil
}

func (t *TemporalStorage) enqueuePendingDeletion(batch *leveldb.Batch, lowerTxID string, record *pendingTxRecord) {
	if record == nil {
		return
	}
	batch.Delete([]byte(t.getPendingTxKey(lowerTxID)))
	for _, key := range record.UtxoKeys {
		batch.Delete([]byte(t.getPendingUtxoKey(key)))
	}
}
