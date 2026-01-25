package zcash

import "gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/utxo"

// storage is the subset of TemporalStorage functionality the ZEC client relies on.
type storage interface {
	FindPendingTxHeight(txID string) (int64, []string, error)
	DeletePendingTxUtxos(txID string) error
	SavePendingTxUtxos(txID string, utxoKeys []string, height int64) error
	CommitPendingTxSpends(txID string) ([]string, int64, error)
	IsUtxoPending(utxoKey string) (bool, error)
	IsUtxoSpent(utxoKey string) (bool, error)
	SaveSelfUtxos(outputs []utxo.SelfTransactionOutput) error
	DeleteSelfUtxo(utxoKey string) error
	GetSelfUtxos() ([]utxo.SelfTransactionOutput, error)
	SavePendingSelfChange(txID string, outputs []utxo.SelfTransactionOutput) error
	GetPendingSelfChange(txID string) ([]utxo.SelfTransactionOutput, error)
	DeletePendingSelfChange(txID string) error
	GetBlockMetas() ([]*utxo.BlockMeta, error)
	GetBlockMeta(height int64) (*utxo.BlockMeta, error)
	SaveBlockMeta(height int64, blockMeta *utxo.BlockMeta) error
	TrackObservedTx(txid string, height int64) (bool, error)
	UntrackObservedTx(txid string) error
	MigrateLegacyObservedTxHeights(currentHeight int64) (int, error)
	PruneObservedTxBeforeHeight(height int64) error
	PruneBlockMeta(height int64, filter utxo.PruneBlockMetaFunc) error
	PrunePendingTxUtxos(height int64) error
	PruneSpentUtxos(height int64) error
	PruneSelfUtxos(height int64) error
}

var _ storage = (*utxo.TemporalStorage)(nil)
