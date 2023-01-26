package thorclient

import (
	"net/http"
	"net/http/httptest"
	"strings"

	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/bifrost/config"
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/x/thorchain/types"
)

type KeysignSuite struct {
	server  *httptest.Server
	bridge  *ThorchainBridge
	cfg     config.ClientConfiguration
	fixture string
}

var _ = Suite(&KeysignSuite{})

func (s *KeysignSuite) SetUpSuite(c *C) {
	s.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.RequestURI, KeysignEndpoint) {
			httpTestHandler(c, rw, s.fixture)
		}
	}))

	cfg, _, kb := SetupThorchainForTest(c)
	s.cfg = cfg
	s.cfg.ChainHost = s.server.Listener.Addr().String()
	var err error
	s.bridge, err = NewThorchainBridge(s.cfg, GetMetricForTest(c), NewKeysWithKeybase(kb, cfg.SignerName, cfg.SignerPasswd))
	s.bridge.httpClient.RetryMax = 1
	c.Assert(err, IsNil)
	c.Assert(s.bridge, NotNil)
}

func (s *KeysignSuite) TearDownSuite(c *C) {
	s.server.Close()
}

func (s *KeysignSuite) TestGetKeysign(c *C) {
	// GENERATE SIGNATURE
	//	txOut := &types.TxOut{
	//		Height: 1718,
	//		TxArray: []types.TxOutItem{
	//			{
	//				Chain: "BNB",
	//				Coin: common.Coin{
	//					Amount: cosmos.NewUint(10000000000),
	//					Asset:  common.BNBAsset,
	//				},
	//				InHash:      "ENULZOBGZHEKFOIBYRLLBELKFZVGXOBLTRQGTOWNDHMPZQMBLGJETOXJLHPVQIKY",
	//				ToAddress:   "tbnb145wcuncewfkuc4v6an0r9laswejygcul43c3wu",
	//				VaultPubKey: "tmayapub1addwnpepqfgpnhk4z80fglgp4cget35dsdzpfxdkudtzw09pm2t0wv6rvhds200t3jf",
	//				GasRate:     1,
	//			},
	//		},
	//	}
	//	buf, err := json.Marshal(txOut)
	//	if err != nil {
	//		fmt.Print(err)
	//		return
	//	}
	//	sig, _, err := kb.Sign("thorchain", buf)
	//	b := base64.StdEncoding.EncodeToString(sig)
	//	fmt.Println(b)
	s.fixture = "../../test/fixtures/endpoints/keysign/template.json"
	pk := types.GetRandomPubKey()
	keysign, err := s.bridge.GetKeysign(1718, pk.String())
	c.Assert(err, IsNil)
	c.Assert(keysign, NotNil)
	c.Assert(keysign.Height, Equals, int64(1718))
	c.Assert(keysign.TxArray[0].Chain, Equals, common.BNBChain)
}
