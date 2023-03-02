package thorchain

import (
	"io/ioutil"

	"gitlab.com/mayachain/thornode/common/cosmos"
	. "gopkg.in/check.v1"
)

type PreTHORNameTestSuite struct{}

var _ = Suite(&PreTHORNameTestSuite{})

func (s *PreTHORNameTestSuite) TestLoadingJson(c *C) {
	// use the mainnet preregister thornames for test
	var err error
	preregisterTHORNames, err = ioutil.ReadFile("preregister_thornames_stagenet.json")
	c.Assert(err, IsNil)

	ctx, _ := setupKeeperForTest(c)
	config := cosmos.GetConfig()
	config.SetBech32PrefixForAccount("smaya", "smayapub")
	names, err := getPreRegisterTHORNames(ctx, 100)
	c.Assert(err, IsNil)
	c.Check(names, HasLen, 1, Commentf("%d", len(names)))
}
