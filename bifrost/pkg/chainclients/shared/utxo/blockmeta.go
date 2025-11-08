package utxo

import (
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"
)

// -------------------------------------------------------------------------------------
// BlockMeta
// -------------------------------------------------------------------------------------

// BlockMeta contains a subset of meta information about a block relevant to Bifrost's
// book keeping of pending operations.
type BlockMeta struct {
	Height       int64  `json:"height"`
	PreviousHash string `json:"previous_hash"`
	BlockHash    string `json:"block_hash"`

	// SelfTransactions records txids that our vaults have broadcast.
	SelfTransactions []string `json:"self_transactions,omitempty"`

	// CustomerTransactions records txids that our vaults have received.
	CustomerTransactions []string `json:"customer_transactions,omitempty"`

	// SpentUtxos records UTXOs that our vaults already used as inputs in outbound transactions.
	SpentUtxos []string `json:"spent_utxos,omitempty"`

	// PendingSpentUtxos records UTXOs that our vaults are about to use as inputs in outbound transactions,
	// to be marked as spent only if the transaction is successfully broadcast.
	PendingSpentUtxos []string `json:"pending_spent_utxos,omitempty"`
}

func NewBlockMeta(previousHash string, height int64, blockHash string) *BlockMeta {
	return &BlockMeta{
		PreviousHash: previousHash,
		Height:       height,
		BlockHash:    blockHash,
	}
}

// AddSelfTransaction adds the provided txid to the BlockMeta self transactions.
func (b *BlockMeta) AddSelfTransaction(txid string) {
	b.SelfTransactions = addTransaction(b.SelfTransactions, txid)
}

// AddCustomerTransaction adds the provided txid to the BlockMeta customer transactions.
func (b *BlockMeta) AddCustomerTransaction(txid string) {
	for _, tx := range b.SelfTransactions {
		if strings.EqualFold(tx, txid) {
			log.Info().Str("txid", txid).Msg("customer txn with matching self txn seen")
			// TODO: when can this occur? comment if expected, or error log if sanity check
			return
		}
	}

	b.CustomerTransactions = addTransaction(b.CustomerTransactions, txid)
}

// RemoveCustomerTransaction removes the provided txid from the BlockMeta customer
// transactions.
func (b *BlockMeta) RemoveCustomerTransaction(txid string) {
	b.CustomerTransactions = removeTransaction(b.CustomerTransactions, txid)
}

// TransactionHashExist returns true if the txid exists in either the self or customer
// transactions for the BlockMeta.
func (b *BlockMeta) TransactionHashExists(hash string) bool {
	for _, item := range b.CustomerTransactions {
		if strings.EqualFold(item, hash) {
			return true
		}
	}
	for _, item := range b.SelfTransactions {
		if strings.EqualFold(item, hash) {
			return true
		}
	}
	return false
}

// AddPendingSpentUtxo registers a UTXO as pending for the specified outbound tx.
func (b *BlockMeta) AddPendingSpentUtxo(txID, utxoOutTxID string, voutIndex uint32) {
	pendingUtxoKey := fmt.Sprintf("%s:%s:%d", strings.ToLower(txID), strings.ToLower(utxoOutTxID), voutIndex)
	b.PendingSpentUtxos = addTransaction(b.PendingSpentUtxos, pendingUtxoKey)
}

// CommitPendingUtxoSpent moves all pending inputs for the tx into SpentUtxos and
// removes their reservation entries. Returns the utxo keys promoted to spent state.
func (b *BlockMeta) CommitPendingUtxoSpent(txID string) []string {
	lowerTxID := strings.ToLower(txID)
	var committed []string
	if len(b.PendingSpentUtxos) == 0 {
		return committed
	}
	remaining := b.PendingSpentUtxos[:0]
	for _, item := range b.PendingSpentUtxos {
		entryTxID, utxoKey, ok := ParsePendingSpentEntry(item)
		if !ok {
			remaining = append(remaining, item)
			continue
		}
		if entryTxID == lowerTxID {
			b.SpentUtxos = addTransaction(b.SpentUtxos, utxoKey)
			committed = append(committed, utxoKey)
			continue
		}
		remaining = append(remaining, item)
	}
	b.PendingSpentUtxos = remaining
	return committed
}

// HasPendingUtxo returns true if the provided utxo key is currently reserved.
func (b *BlockMeta) HasPendingUtxo(utxoKey string) bool {
	target := strings.ToLower(utxoKey)
	for _, item := range b.PendingSpentUtxos {
		_, entryKey, ok := ParsePendingSpentEntry(item)
		if ok && entryKey == target {
			return true
		}
	}
	return false
}

// HasSpentUtxo returns true if the provided utxo key has been marked spent.
func (b *BlockMeta) HasSpentUtxo(utxoKey string) bool {
	target := strings.ToLower(utxoKey)
	for _, item := range b.SpentUtxos {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

// ------------------------------ internal ------------------------------

func addTransaction(hashes []string, txid string) []string {
	var exist bool
	for _, tx := range hashes {
		if strings.EqualFold(tx, txid) {
			exist = true
			break
		}
	}
	if !exist {
		hashes = append(hashes, txid)
	}
	return hashes
}

func removeTransaction(hashes []string, txid string) []string {
	idx := 0
	toDelete := false
	for i, tx := range hashes {
		if strings.EqualFold(tx, txid) {
			idx = i
			toDelete = true
			break
		}
	}
	if toDelete {
		hashes = append(hashes[:idx], hashes[idx+1:]...)
	}
	return hashes
}

func ParsePendingSpentEntry(entry string) (string, string, bool) {
	parts := strings.Split(entry, ":")
	if len(parts) != 3 {
		return "", "", false
	}
	return strings.ToLower(parts[0]), fmt.Sprintf("%s:%s", strings.ToLower(parts[1]), parts[2]), true
}
