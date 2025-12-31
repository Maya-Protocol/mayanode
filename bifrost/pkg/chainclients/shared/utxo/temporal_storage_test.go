package utxo

import (
	"encoding/binary"
	"fmt"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/storage"
	. "gopkg.in/check.v1"
)

type BitcoinTemporalStorageTestSuite struct{}

var _ = Suite(
	&BitcoinTemporalStorageTestSuite{},
)

func (s *BitcoinTemporalStorageTestSuite) TestNewTemporalStorage(c *C) {
	memStorage := storage.NewMemStorage()
	db, err := leveldb.Open(memStorage, nil)
	c.Assert(err, IsNil)
	dbTemporalStorage, err := NewTemporalStorage(db, 0)
	c.Assert(err, IsNil)
	c.Assert(dbTemporalStorage, NotNil)
	c.Assert(db.Close(), IsNil)
}

func (s *BitcoinTemporalStorageTestSuite) TestTemporalStorage(c *C) {
	memStorage := storage.NewMemStorage()
	db, err := leveldb.Open(memStorage, nil)
	c.Assert(err, IsNil)
	store, err := NewTemporalStorage(db, 0)
	c.Assert(err, IsNil)
	c.Assert(store, NotNil)

	blockMeta := NewBlockMeta("00000000000000d9cba4b81d1f8fb5cecd54e4ec3104763ba937aa7692a86dc5",
		1722479,
		"00000000000000ca7a4633264b9989355e9709f9e9da19506b0f636cc435dc8f")
	c.Assert(store.SaveBlockMeta(blockMeta.Height, blockMeta), IsNil)

	key := store.getBlockMetaKey(blockMeta.Height)
	c.Assert(key, Equals, fmt.Sprintf(PrefixBlockMeta+"%d", blockMeta.Height))

	bm, err := store.GetBlockMeta(blockMeta.Height)
	c.Assert(err, IsNil)
	c.Assert(bm, NotNil)

	nbm, err := store.GetBlockMeta(1024)
	c.Assert(err, IsNil)
	c.Assert(nbm, IsNil)
	hash := "random-tx-hash"
	for i := 0; i < 1024; i++ {
		bm := NewBlockMeta(fmt.Sprintf("prev-%d", i), int64(i), fmt.Sprintf("hash-%d", i))
		if i == 0 {
			bm.AddSelfTransaction(hash)
		}
		c.Assert(store.SaveBlockMeta(bm.Height, bm), IsNil)
	}
	blockMetas, err := store.GetBlockMetas()
	c.Assert(err, IsNil)
	c.Assert(blockMetas, HasLen, 1025)
	c.Assert(store.PruneBlockMeta(1000, func(meta *BlockMeta) bool {
		return !meta.TransactionHashExists(hash)
	}), IsNil)
	allBlockMetas, err := store.GetBlockMetas()
	c.Assert(err, IsNil)
	c.Assert(allBlockMetas, HasLen, 26)

	fee, vSize, err := store.GetTransactionFee()
	c.Assert(err, NotNil)
	c.Assert(fee, Equals, 0.0)
	c.Assert(vSize, Equals, int32(0))
	// upsert transaction fee
	c.Assert(store.UpsertTransactionFee(1.0, 1), IsNil)
	fee, vSize, err = store.GetTransactionFee()
	c.Assert(err, IsNil)
	c.Assert(fee, Equals, 1.0)
	c.Assert(vSize, Equals, int32(1))
	c.Assert(db.Close(), IsNil)
}

func (s *BitcoinTemporalStorageTestSuite) TestPruneMempoolTx(c *C) {
	memStorage := storage.NewMemStorage()
	db, err := leveldb.Open(memStorage, nil)
	c.Assert(err, IsNil)

	store, err := NewTemporalStorage(db, 4)
	c.Assert(err, IsNil)

	added, err := store.TrackMempoolTx("tx1")
	c.Assert(err, IsNil)
	c.Assert(added, Equals, true)
	added, err = store.TrackMempoolTx("tx2")
	c.Assert(err, IsNil)
	c.Assert(added, Equals, true)

	err = store.PruneMempoolTx(func(txid string) bool {
		return txid == "tx1"
	})
	c.Assert(err, IsNil)

	exists, err := db.Has([]byte("mempool-tx1"), nil)
	c.Assert(err, IsNil)
	c.Assert(exists, Equals, false)
	exists, err = db.Has([]byte("mempool-tx2"), nil)
	c.Assert(err, IsNil)
	c.Assert(exists, Equals, true)

	c.Assert(store.mempoolTxIDCache.Contains("mempool-tx1"), Equals, false)
	c.Assert(store.mempoolTxIDCache.Contains("mempool-tx2"), Equals, true)

	c.Assert(db.Close(), IsNil)
}

// TODO: remove on next release (V127+ // feature/dash-scanner-instantlock-chainlock)
func (s *BitcoinTemporalStorageTestSuite) TestMigrateLegacyObservedTxHeights(c *C) {
	memStorage := storage.NewMemStorage()
	db, err := leveldb.Open(memStorage, nil)
	c.Assert(err, IsNil)

	store, err := NewTemporalStorage(db, 0)
	c.Assert(err, IsNil)

	bm10 := NewBlockMeta("", 10, "")
	bm10.AddCustomerTransaction("TXA")
	c.Assert(store.SaveBlockMeta(bm10.Height, bm10), IsNil)

	bm12 := NewBlockMeta("", 12, "")
	bm12.AddCustomerTransaction("txa")
	bm12.AddSelfTransaction("txb")
	c.Assert(store.SaveBlockMeta(bm12.Height, bm12), IsNil)

	// Legacy format: observed-<txid> -> value=<txid>
	c.Assert(db.Put([]byte(store.getObservedTxKey("txa")), []byte("txa"), nil), IsNil)
	c.Assert(db.Put([]byte(store.getObservedTxKey("txc")), []byte("txc"), nil), IsNil) // not present in block metas

	// New format: observed-<txid> -> value=<8-byte height>
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(5))
	c.Assert(db.Put([]byte(store.getObservedTxKey("txd")), buf, nil), IsNil)

	migrated, err := store.MigrateLegacyObservedTxHeights(100)
	c.Assert(err, IsNil)
	c.Assert(migrated, Equals, 2)

	val, err := db.Get([]byte(store.getObservedTxKey("txa")), nil)
	c.Assert(err, IsNil)
	c.Assert(len(val), Equals, 8)
	c.Assert(int64(binary.BigEndian.Uint64(val)), Equals, int64(12)) // uses highest block meta height

	val, err = db.Get([]byte(store.getObservedTxKey("txc")), nil)
	c.Assert(err, IsNil)
	c.Assert(len(val), Equals, 8)
	c.Assert(int64(binary.BigEndian.Uint64(val)), Equals, int64(100)) // defaults to current height

	val, err = db.Get([]byte(store.getObservedTxKey("txd")), nil)
	c.Assert(err, IsNil)
	c.Assert(len(val), Equals, 8)
	c.Assert(int64(binary.BigEndian.Uint64(val)), Equals, int64(5)) // unchanged

	c.Assert(db.Close(), IsNil)
}
