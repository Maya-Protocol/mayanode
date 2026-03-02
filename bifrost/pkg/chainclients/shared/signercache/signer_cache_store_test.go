package signercache

import (
	"testing"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/storage"
	. "gopkg.in/check.v1"
)

func TestPackage(t *testing.T) { TestingT(t) }

type CacheStoreTestSuite struct{}

var _ = Suite(&CacheStoreTestSuite{})

func newTestStore(c *C) (*CacheStore, *leveldb.DB) {
	db, err := leveldb.Open(storage.NewMemStorage(), nil)
	c.Assert(err, IsNil)
	return NewCacheStore(db), db
}

// TestGetTransactionHash_NotFound verifies that GetTransactionHash returns ("", nil)
// when no reverse mapping exists, so shouldClearStaleCache can clear the stale entry.
// This covers the case where signed-v6- was written but rev-map-v6- was never written
// (e.g. crash between writes, or signed by an older bifrost without the reverse map).
func (s *CacheStoreTestSuite) TestGetTransactionHash_NotFound(c *C) {
	store, db := newTestStore(c)
	defer db.Close()

	// signed-v6- key is set (HasSigned = true) but rev-map-v6- key is absent.
	err := store.SetSigned("cacheHash123")
	c.Assert(err, IsNil)
	c.Assert(store.HasSigned("cacheHash123"), Equals, true)

	// GetTransactionHash should return ("", nil), not ("", ErrNotFound).
	txHash, err := store.GetTransactionHash("cacheHash123")
	c.Assert(err, IsNil)
	c.Assert(txHash, Equals, "")
}

// TestGetTransactionHash_WithMapping verifies the normal path where both keys exist.
func (s *CacheStoreTestSuite) TestGetTransactionHash_WithMapping(c *C) {
	store, db := newTestStore(c)
	defer db.Close()

	err := store.SetTransactionHashMap("cacheHash456", "onChainTxABC")
	c.Assert(err, IsNil)

	txHash, err := store.GetTransactionHash("cacheHash456")
	c.Assert(err, IsNil)
	c.Assert(txHash, Equals, "onChainTxABC")
}
