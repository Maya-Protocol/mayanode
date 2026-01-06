package zcash

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcec"
	"github.com/btcsuite/btcutil"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"

	"github.com/cosmos/cosmos-sdk/crypto/hd"
	cKeys "github.com/cosmos/cosmos-sdk/crypto/keyring"
	ctypes "gitlab.com/mayachain/binance-sdk/common/types"

	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient/types"
	"gitlab.com/mayachain/mayanode/bifrost/metrics"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/shared/utxo"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/zcash/rpc"
	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/cmd"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
	openapi "gitlab.com/mayachain/mayanode/openapi/gen"

	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/mayanode/config"
	types2 "gitlab.com/mayachain/mayanode/x/mayachain/types"
)

func TestPackage(t *testing.T) { TestingT(t) }

type ZcashSuite struct {
	client                 *Client
	bridge                 mayaclient.MayachainBridge
	mayaServer             *httptest.Server
	zcashServer            *httptest.Server
	cfg                    config.BifrostChainConfiguration
	m                      *metrics.Metrics
	keys                   *mayaclient.Keys
	defaultShieldedInbound *openapi.InboundAddress
}

var _ = Suite(&ZcashSuite{})

var (
	testToAddressForGeneratingPayloadForTestBroadcastTx = "tmPBsn8p1rxKUvxu7sgXsZXkdSt1GpB12HD"
	testToAddressTestnet                                = []string{"tmNUFAr71YAW3eXetm8fhx7k8zpUJYQiKZP", "tmWJQXMC6h9hh3ohjxnnS25o3pEFe1HR8zr"}
	testToAddressMainnet                                = []string{"t1aJu87TESh1aWd5pZSAd71XWnCRNfc1N4Y", "t1Vot4rGfSqZf3JjT8sY3i7yT1rF9rN5kQp"}
)

const (
	mainnetVaultPubKeyStr = "mayapub1addwnpepqw0anseu8gqs52equc5phn980d78p2c8q7t2pwl92eg4lflr92hmu9xl2za"
	testnetVaultPubKeyStr = "tmayapub1addwnpepqflvfv08t6qt95lmttd6wpf3ss8wx63e9vf6fvyuj2yy6nnyna5769e5dlr"
	pruneEverythingHeight = math.MaxInt64
)

var testSnapshotWallets = []struct{ addr, privKeyWIF, pubKeyHex, pubKey string }{
	{
		addr:       "tmCtf4gJ8eb8mXh7hBk6DVW2byu41wPo1GN",
		privKeyWIF: "cPNv8b9wphTyDzGzD1TuZchopJY9nrxGqHmoU1dkw69ML1bRagZv",
		pubKeyHex:  "0390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81f",
		pubKey:     "tmayapub1addwnpepqwg0u7w3wxdtvqmfe8n3quu6a7ua0k6pzue65ugmgeakqge0glvp7t0p3ng",
	},
	{
		addr:       "tmLqsSEy6cDjcTnRUd3ENKu1wWAckuiVUFx",
		privKeyWIF: "cQ24hdAZXPXSP5DHmRADhLEYQ67NsTSpZS57AsDNM2wiho4n1CvQ",
		pubKeyHex:  "03a340c6b85f4a85c7d63c7c604237a94b388be547728b02ac9bd944c893afa55b",
		pubKey:     "tmayapub1addwnpepqw35p34cta9gt37k837xqs3h499n3zl9gaegkq4vn0v5fjyn47j4kuutge7",
	},
	{
		addr:       "tmAYgqddmQhUY6GnbUmCMyRwC7HcVnVZgWU",
		privKeyWIF: "cT5r3oWRA7aezz7EA9h68QzscJkL2P69faJ5hrZN35RRp5C5eZYK",
		pubKeyHex:  "021c85731e9c8318ec8d29247ccfd0ec5695953b4df978e8507e40bbedef72fcbb",
		pubKey:     "tmayapub1addwnpepqgwg2uc7njp33myd9yj8en7sa3tft9fmfhuh36zs0eqthm00wt7tkahw5jy",
	},
}

type rpcErrorResponse struct {
	code    int
	message string
}

func (e rpcErrorResponse) Error() string {
	return e.message
}

var sendRawTxOverride func(raw string) (string, error)

func cloneInboundAddress(inbound *openapi.InboundAddress) *openapi.InboundAddress {
	if inbound == nil {
		return nil
	}
	copy := *inbound
	if inbound.ShieldedMemoConfig != nil {
		cfgCopy := *inbound.ShieldedMemoConfig
		copy.ShieldedMemoConfig = &cfgCopy
	}
	return &copy
}

type mockShieldedBridge struct {
	mayaclient.MayachainBridge
	inbound *openapi.InboundAddress
	mimir   map[string]int64
}

func (m mockShieldedBridge) GetInboundAddressForChain(chain common.Chain) (*openapi.InboundAddress, error) {
	if m.inbound != nil {
		return m.inbound, nil
	}
	return m.MayachainBridge.GetInboundAddressForChain(chain)
}

func (m mockShieldedBridge) GetMimir(key string) (int64, error) {
	if v, ok := m.mimir[key]; ok {
		return v, nil
	}
	return m.MayachainBridge.GetMimir(key)
}

func (s *ZcashSuite) withShieldedBridgeOverrides(inbound *openapi.InboundAddress, overrides map[string]int64) func() {
	original := s.client.bridge
	s.client.bridge = mockShieldedBridge{
		MayachainBridge: original,
		inbound:         cloneInboundAddress(inbound),
		mimir:           overrides,
	}
	return func() {
		s.client.bridge = original
	}
}

func (s *ZcashSuite) withShieldedMimir(overrides map[string]int64) func() {
	return s.withShieldedBridgeOverrides(s.defaultShieldedInbound, overrides)
}

func stubDecryptors(
	sapling func([]byte, []byte, uint32, zec.Network) (string, error),
	orchard func([]byte, []byte, uint32, zec.Network) (string, error),
) func() {
	origSapling := decryptSaplingMemo
	origOrchard := decryptOrchardMemo
	decryptSaplingMemo = sapling
	decryptOrchardMemo = orchard
	return func() {
		decryptSaplingMemo = origSapling
		decryptOrchardMemo = origOrchard
	}
}

func stubShieldedOutputDecryptor(
	fn func([]byte, zec.Network, uint32) ([]zec.DecryptedShieldedOutput, error),
) func() {
	orig := decryptShieldedOutputs
	decryptShieldedOutputs = fn
	return func() {
		decryptShieldedOutputs = orig
	}
}

func (s *ZcashSuite) SetUpSuite(c *C) {
	types2.SetupConfigForTest()
	ctypes.Network = ctypes.TestNetwork

	s.m = GetMetricForTest(c)
	s.cfg = config.BifrostChainConfiguration{
		ChainID:     "ZEC",
		ChainHost:   "localhost",
		RPCHost:     "localhost:18232", // :8232 for zcash mainnet
		UserName:    "mayachain",
		Password:    "password",
		DisableTLS:  true,
		HTTPostMode: true,
		BlockScanner: config.BifrostBlockScannerConfiguration{
			StartBlockHeight: 1, // avoids querying mayachain for block height
		},
	}
	ns := strconv.Itoa(time.Now().Nanosecond())

	mayadir := filepath.Join(os.TempDir(), ns, ".mayacli")
	cfg := config.BifrostClientConfiguration{
		ChainID:         "ZEC",
		ChainHost:       "localhost",
		ChainRPC:        "localhost",
		SignerName:      "mayachain",
		SignerPasswd:    "password",
		ChainHomeFolder: mayadir,
	}

	types2.SetupConfigForTest()
	ctypes.Network = ctypes.TestNetwork

	kb := cKeys.NewInMemory()
	_, _, err := kb.NewMnemonic("mayachain", cKeys.English, cmd.BASEChainHDPath, "password", hd.Secp256k1)
	c.Assert(err, IsNil)
	s.keys = mayaclient.NewKeysWithKeybase(kb, cfg.SignerName, cfg.SignerPasswd)
	c.Assert(err, IsNil)

	s.setupMayaMockServer(c)
	cfg.ChainHost = s.mayaServer.Listener.Addr().String()
	s.bridge, err = mayaclient.NewMayachainBridge(cfg, s.m, s.keys)
	c.Assert(err, IsNil)

	s.setupZcashMockServer(c)
	// mock rpc calls
	s.cfg.RPCHost = s.zcashServer.Listener.Addr().String()
	s.client, err = NewClient(s.keys, s.cfg, nil, s.bridge, s.m)
	c.Assert(err, IsNil)
	c.Assert(s.client, NotNil)
	c.Assert(zec.InitZec(), IsNil)

	network := s.client.getChainCfg().Net
	if network != zec.NetworkRegtest {
		c.Skip("shielded memo fixture only available for regtest network")
	}
	info, err := zec.DeriveInboundShieldedInfo("letter advice cage absurd amount doctor acoustic avoid letter advice cage above", network)
	c.Assert(err, IsNil)
	inbound := openapi.NewInboundAddress(false)
	inbound.SetChain(common.ZECChain.String())
	shieldedMemoConfig := openapi.NewShieldedMemoConfig(true)
	shieldedMemoConfig.SetUnifiedAddress(info.Ua)
	shieldedMemoConfig.SetUivk(info.Uivk)
	inbound.ShieldedMemoConfig = shieldedMemoConfig
	s.defaultShieldedInbound = cloneInboundAddress(inbound)
}

func (s *ZcashSuite) TearDownSuite(c *C) {
}

func (s *ZcashSuite) SetUpTest(c *C) {
	// select the first wallet as vault
	s.selectWallet(c, 0)
	s.pruneAllTemporalState(c)
}

func (s *ZcashSuite) pruneAllTemporalState(c *C) {
	c.Assert(s.client.temporalStorage.PruneBlockMeta(pruneEverythingHeight, nil), IsNil)
	c.Assert(s.client.temporalStorage.PrunePendingTxUtxos(pruneEverythingHeight), IsNil)
	c.Assert(s.client.temporalStorage.PruneSpentUtxos(pruneEverythingHeight), IsNil)
}

func (s *ZcashSuite) restartZecd(c *C) {
	// select the first wallet as vault
	s.selectWallet(c, 0)
}

func httpTestHandler(c *C, rw http.ResponseWriter, fixture string) {
	content, err := os.ReadFile(fixture)
	if err != nil {
		c.Fatal(err)
	}
	if len(content) == 0 {
		c.Fatalf("invalid fixture file name %s", fixture)
	}
	rw.Header().Set("Content-Type", "application/json")
	if _, err := rw.Write(content); err != nil {
		c.Fatal(err)
	}
}

func httpTestStringHandler(c *C, rw http.ResponseWriter, fixture string) {
	content := []byte(fixture)
	if len(content) == 0 {
		c.Fatalf("invalid fixture file name %s", fixture)
	}
	rw.Header().Set("Content-Type", "application/json")
	if _, err := rw.Write(content); err != nil {
		c.Fatal(err)
	}
}

func (s *ZcashSuite) setupMayaMockServer(c *C) {
	s.mayaServer = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasPrefix(req.RequestURI, "/mayachain/node/"):
			httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/nodeaccount/template.json")
		case req.RequestURI == "/mayachain/lastblock":
			httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/lastblock/btc.json")
		case strings.HasPrefix(req.RequestURI, "/auth/accounts/"):
			_, err := rw.Write([]byte(`{ "jsonrpc": "2.0", "id": "", "result": { "height": "0", "result": { "value": { "account_number": "0", "sequence": "0" } } } }`))
			c.Assert(err, IsNil)
		case req.RequestURI == "/txs":
			_, err := rw.Write([]byte(`{"height": "1", "txhash": "AAAA000000000000000000000000000000000000000000000000000000000000", "logs": [{"success": "true", "log": ""}]}`))
			c.Assert(err, IsNil)
		case strings.HasPrefix(req.RequestURI, mayaclient.AsgardVault):
			httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/vaults/asgard.json")
		case req.RequestURI == "/mayachain/mimir/key/MaxUTXOsToSpend":
			_, err := rw.Write([]byte(`-1`))
			c.Assert(err, IsNil)
		case req.RequestURI == "/mayachain/vaults/pubkeys":
			if common.CurrentChainNetwork == common.MainNet {
				httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/vaults/pubKeys-Mainnet.json")
			} else {
				httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/vaults/pubKeys.json")
			}
		case strings.HasPrefix(req.RequestURI, "/mayachain/vaults") && strings.HasSuffix(req.RequestURI, "/signers"):
			httpTestHandler(c, rw, "../../../../test/fixtures/endpoints/tss/keysign_party.json")
		}
	}))
}

func (s *ZcashSuite) setupZcashMockServer(c *C) {
	s.zcashServer = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		getIntParam := func(params []interface{}, i int) int64 {
			c.Assert(len(params) >= i+1, Equals, true, Commentf("getblockhash requires 1 parameter"))
			numFloat, ok := params[0].(float64) // JSON numbers are unmarshaled as float64
			c.Assert(ok, Equals, true, Commentf("getblockhash: invalid parameter type: %T, expected numeric", params[0]))
			return int64(numFloat) // Convert float64 to int64 (height)
		}

		if req.RequestURI == "/" { // nolint
			r := struct {
				Method string        `json:"method"`
				Params []interface{} `json:"params"`
			}{}
			_ = json.NewDecoder(req.Body).Decode(&r)

			switch r.Method {
			case "getblockhash":
				height := getIntParam(r.Params, 0)
				if height == 182 {
					httpTestHandler(c, rw, "../../../../test/fixtures/btc/blockhash.json")
				} else {
					c.Fatalf("unexpected rpc call params for method %s %+v", r.Method, r.Params)
				}
			case "getblockcount":
				if common.CurrentChainNetwork.SoftEquals(common.MainNet) {
					httpTestStringHandler(c, rw, `{"result": 2730000, "error": null, "id": 3}`)
				} else {
					httpTestStringHandler(c, rw, `{"result": 186, "error": null, "id": 3}`)
				}
			case "getrawmempool":
				// Default to an empty mempool for unit tests.
				httpTestStringHandler(c, rw, `{"result": [], "error": null, "id": 3}`)
			case "getrawmemo":
				memo := ""
				if len(r.Params) > 0 {
					if txid, ok := r.Params[0].(string); ok && len(txid) == 64 {
						memo = "OUT:" + strings.ToUpper(txid)
					}
				}
				httpTestStringHandler(c, rw, fmt.Sprintf(`{"result": %q, "error": null, "id": 3}`, memo))
			case "sendrawtransaction":
				if sendRawTxOverride != nil {
					rawHex, _ := r.Params[0].(string)
					result, overrideErr := sendRawTxOverride(rawHex)
					if overrideErr != nil {
						errResp := rpcErrorResponse{code: -1, message: overrideErr.Error()}
						if typed, ok := overrideErr.(rpcErrorResponse); ok {
							errResp = typed
						}
						rw.WriteHeader(500)
						_ = json.NewEncoder(rw).Encode(map[string]interface{}{
							"result": nil,
							"error": map[string]interface{}{
								"code":    errResp.code,
								"message": errResp.message,
							},
							"id": 1,
						})
					} else {
						httpTestStringHandler(c, rw, fmt.Sprintf(`{"result": "%s","error": null,"id": 1}`, result))
					}
					return
				}
				switch r.Params[0] {
				case "68656c6c6f20776f726c64": // "hello world"
					errorResponse := map[string]interface{}{
						"error": map[string]interface{}{
							"code":    -22,
							"message": "TX decode failed",
						},
						"result": nil,
						"id":     1,
					}
					rw.WriteHeader(500)
					_ = json.NewEncoder(rw).Encode(errorResponse)
					return
				case "050000800a27a7265510e7c800000000d300000001d9cff0f746eae15e3f59eb448f1e0d95785ce7f213a26922ba5168407970a3ea000000006b483045022100b32d055ad1926f452e1ceeb012491653ed2d55f872d2a8d378cb7ff27cb91bde022047af55d2907559c0b18ea86c973029ef4dbe5d22a8eb35e5ecac1fbf8d8108cd01210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffff0264000000000000001976a91493ce48570b55c42c2af816aeaba06cfee1224fae88ac1cf06759000000001976a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac000000":
					httpTestStringHandler(c, rw, `{"result": "1e51b1c68520804a64e96e4d6614d141e1e68bd2eeaeb20a2e887c7f189c9116","error": null,"id": 3}`) // ++++
				case "050000800a27a726f04dec4d0000000000000000022ee093d5edb298fa2134117e96da929738c44bdfe4aab3ecbcc139fb1f43572a010000006b483045022100fe75a57c978aab84471af9aaa59e4dbaa160cb1d3956ae48c843f962a4a17bb10220611170f545358bf317334df0d6fd8405d056fcd8c136b6ff8c7bd2c6180d2a8d01210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffffd9cff0f746eae15e3f59eb448f1e0d95785ce7f213a26922ba5168407970a3ea000000006a47304402207c70bf80d006c5864af21f630cec2841c95083ef1562aa7a193d5fb8749bd787022022851008ec765a184949c08826d678cf1b0cb7eb12a8bad2dd01d11c07c7283f01210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffff0364000000000000001976a9148beeab42389192446176efebc352684fc6a095fa88ac0000000000000000466a444f55543a34443931414441464136393736354537383035423546463246334130424131444245363945333741314346434432304334384239394335323841413345453837d4706d83010000001976a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac000000":
					httpTestStringHandler(c, rw, `{"result": "e3561918dbef6e82f44edb093997b4a9fe31524d87b69da1e4aebf7a954af5a6","error": null,"id": 1}`)
				case "050000800a27a726f04dec4d0000000000000000022ee093d5edb298fa2134117e96da929738c44bdfe4aab3ecbcc139fb1f43572a010000006b483045022100c76db320533427ba8b98216596b5ba3abfdbccbb7cdc28fd7fc04efb4100e93702205fb63705021f458f948ad577cd472d7d8c0cf7467039821c25e28471a3b10f6701210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffffd9cff0f746eae15e3f59eb448f1e0d95785ce7f213a26922ba5168407970a3ea000000006b483045022100a8bec62c59c64496c0ec4161d27bf28091c189ebd05916dbc9858a5ecd2664a902206c0cf6288615ad8f15f3c342f1d47505f80a7ddfab4ef307182d51bdd6f62aa001210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffff0364000000000000001976a914e1d352d21f78478ff14ba9fe1bb4964019c45b3588ac0000000000000000466a444f55543a34443931414441464136393736354537383035423546463246334130424131444245363945333741314346434432304334384239394335323841413345453837d4706d83010000001976a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac000000":
					httpTestStringHandler(c, rw, `{"result": "ff7457f21209e69ef11a45957cfd7b45d39c2a93c5af113bc50404c2c6ac7584","error": null,"id": 1}`)
				default:
					payloadHex, ok := r.Params[0].(string)
					if !ok {
						c.Fatalf("unexpected param type for sendrawtransaction: %+v", r.Params[0])
					}
					sum := sha256.Sum256([]byte(payloadHex))
					txID := hex.EncodeToString(sum[:])
					httpTestStringHandler(c, rw, fmt.Sprintf(`{"result": "%s","error": null,"id": 42}`, txID))
				}
			case "getblock":
				if r.Params[0] == "000000008de7a25f64f9780b6c894016d2c63716a89f7c9e704ebb7e8377a0c8" { // height 182
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/block.json")
				}
			case "getrawtransaction":
				switch r.Params[0] {
				case "e0f77e8fb935ed8046aeacc1a9d3e524a0fc99734a62badd128c1af1c643cfe2",
					"1e51b1c68520804a64e96e4d6614d141e1e68bd2eeaeb20a2e887c7f189c9116",
					"d6c0eebf004bce52273d94c4031f6a7c41835dd457af36015ba33f69b9636192": // (self-change tracking)
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/tx-e0f7.json")
				case "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9":
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/tx-eaa3.json")
				// Added for sapling real tx fixture dependencies
				case "2f6cf0fd7b084a93ead60ee982d482d0ab53b5f0656aa971d6468dcebf0f009d":
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/tx-2f6c.json")
				case "1cb7e858e34379ef816ad094909f014a5123a67b1fdd2eae67e26cfb0bb06d31":
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/tx-1cb7.json")
				default:
					c.Fatalf("unexpected rpc call params for method %s %+v", r.Method, r.Params)
				}
			case "decoderawtransaction":
				switch r.Params[0] {
				case "050000800a27a726f04dec4d0000000000000000022ee093d5edb298fa2134117e96da929738c44bdfe4aab3ecbcc139fb1f43572a010000006b483045022100fe75a57c978aab84471af9aaa59e4dbaa160cb1d3956ae48c843f962a4a17bb10220611170f545358bf317334df0d6fd8405d056fcd8c136b6ff8c7bd2c6180d2a8d01210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffffd9cff0f746eae15e3f59eb448f1e0d95785ce7f213a26922ba5168407970a3ea000000006a47304402207c70bf80d006c5864af21f630cec2841c95083ef1562aa7a193d5fb8749bd787022022851008ec765a184949c08826d678cf1b0cb7eb12a8bad2dd01d11c07c7283f01210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffff0364000000000000001976a9148beeab42389192446176efebc352684fc6a095fa88ac0000000000000000466a444f55543a34443931414441464136393736354537383035423546463246334130424131444245363945333741314346434432304334384239394335323841413345453837d4706d83010000001976a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac000000":
					httpTestStringHandler(c, rw, `{"result": {"txid": "e3561918dbef6e82f44edb093997b4a9fe31524d87b69da1e4aebf7a954af5a6"},"error": null,"id": 3}`)
				case "050000800a27a726f04dec4d0000000000000000022ee093d5edb298fa2134117e96da929738c44bdfe4aab3ecbcc139fb1f43572a010000006b483045022100c76db320533427ba8b98216596b5ba3abfdbccbb7cdc28fd7fc04efb4100e93702205fb63705021f458f948ad577cd472d7d8c0cf7467039821c25e28471a3b10f6701210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffffd9cff0f746eae15e3f59eb448f1e0d95785ce7f213a26922ba5168407970a3ea000000006b483045022100a8bec62c59c64496c0ec4161d27bf28091c189ebd05916dbc9858a5ecd2664a902206c0cf6288615ad8f15f3c342f1d47505f80a7ddfab4ef307182d51bdd6f62aa001210390fe79d1719ab60369c9e710739aefb9d7db411733aa711b467b60232f47d81fffffffff0364000000000000001976a914e1d352d21f78478ff14ba9fe1bb4964019c45b3588ac0000000000000000466a444f55543a34443931414441464136393736354537383035423546463246334130424131444245363945333741314346434432304334384239394335323841413345453837d4706d83010000001976a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac000000":
					httpTestStringHandler(c, rw, `{"result": {"txid": "ff7457f21209e69ef11a45957cfd7b45d39c2a93c5af113bc50404c2c6ac7584"},"error": null,"id": 3}`)
				default:
					c.Fatalf("unexpected rpc call params for method %s %+v", r.Method, r.Params)
				}
			case "getaddressbalance":
				httpTestHandler(c, rw, "../../../../test/fixtures/zcash/balance.json")
			case "getaddressutxos":
				var requestData struct {
					Addresses []string `json:"addresses"`
					ChainInfo bool     `json:"chainInfo"`
				}
				jsonData, err := json.Marshal(r.Params[0])
				if err == nil {
					err = json.Unmarshal(jsonData, &requestData)
				}
				if err != nil {
					httpTestHandler(c, rw, "../../../../test/fixtures/zcash/utxos.json")
				} else {
					switch requestData.Addresses[0] {
					case "tmLqsSEy6cDjcTnRUd3ENKu1wWAckuiVUFx":
						httpTestHandler(c, rw, "../../../../test/fixtures/zcash/utxos-fx.json")
					case "tmAYgqddmQhUY6GnbUmCMyRwC7HcVnVZgWU":
						httpTestHandler(c, rw, "../../../../test/fixtures/zcash/utxos-wu.json")
					case "tmCtf4gJ8eb8mXh7hBk6DVW2byu41wPo1GN":
						httpTestHandler(c, rw, "../../../../test/fixtures/zcash/utxos-gn.json")
					default:
						httpTestHandler(c, rw, "../../../../test/fixtures/zcash/utxos.json")
					}
				}
			case "generate":
				httpTestStringHandler(c, rw, `{"result": ["0e32bdebf0e4ecdeb3edb88767cb09193b54e2c2307f77eb2fe0211c47d1deae"],"error": null,"id": 3}`)
			default:
				c.Fatalf("unexpected rpc call params for method %s %+v", r.Method, r.Params)
			}
		}
	}))
}

func (s *ZcashSuite) getTestSnapshotWallet(c *C, ndx int) (_addr string, _privKeyBytes, _pubKeyBytes []byte) {
	w := testSnapshotWallets[ndx]
	wif, err := btcutil.DecodeWIF(w.privKeyWIF)
	c.Assert(err, IsNil)
	privKeyBytes := wif.PrivKey.Serialize()
	pubKey := btcec.PublicKey(wif.PrivKey.PublicKey)
	pubKeyBytes := pubKey.SerializeCompressed()
	return w.addr, privKeyBytes, pubKeyBytes
}

func (s *ZcashSuite) updateClientKeys(c *C, privKeyBytes []byte) {
	var err error
	pkey, pubkey := btcec.PrivKeyFromBytes(btcec.S256(), privKeyBytes)
	// pkey, pubkey := btcec.PrivKeyFromBytes(privKeyBytes)
	s.client.ksWrapper, err = NewKeySignWrapper(pkey, s.client.ksWrapper.tssKeyManager)
	c.Assert(err, IsNil)
	// Convert btcec.PublicKey to Cosmos SDK secp256k1.PubKey
	cosmosPubKey := &secp256k1.PubKey{Key: pubkey.SerializeCompressed()}
	// Convert to Bech32 string
	bech32PubKey, err := cosmos.Bech32ifyPubKey(cosmos.Bech32PubKeyTypeAccPub, cosmosPubKey)
	c.Assert(err, IsNil)
	s.client.nodePubKey, err = common.NewPubKey(bech32PubKey)
	c.Assert(err, IsNil)
	s.client.nodeAddress, err = s.client.nodePubKey.GetAddress(common.ZECChain)
	c.Assert(err, IsNil)
}

func (s *ZcashSuite) selectWallet(c *C, i int) {
	_, privKeyBytes, _ := s.getTestSnapshotWallet(c, i)
	s.updateClientKeys(c, privKeyBytes)
}

func (s *ZcashSuite) setRandomClientKeys(c *C) {
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	c.Assert(err, IsNil)
	// Generate the private key using the secret
	privKeyHex := getPrivKeyHexFromSecret(secret)
	privKeyBytes, err := hex.DecodeString(privKeyHex)
	c.Assert(err, IsNil)
	s.updateClientKeys(c, privKeyBytes)
}

func (s *ZcashSuite) mustGetDefaultVaultAddress(c *C) string {
	var (
		pk  common.PubKey
		err error
	)
	if common.CurrentChainNetwork == common.MainNet {
		pk, err = common.NewPubKey(mainnetVaultPubKeyStr)
	} else {
		pk, err = common.NewPubKey(testnetVaultPubKeyStr)
	}
	c.Assert(err, IsNil)
	addr, err := pk.GetAddress(s.client.GetChain())
	c.Assert(err, IsNil)
	return addr.String()
}

var m *metrics.Metrics

func GetMetricForTest(c *C) *metrics.Metrics {
	if m == nil {
		var err error
		m, err = metrics.NewMetrics(config.BifrostMetricsConfiguration{
			Enabled:      false,
			ListenPort:   9000,
			ReadTimeout:  time.Second / 10,
			WriteTimeout: time.Second / 10,
			Chains:       common.Chains{common.ZECChain},
		})
		c.Assert(m, NotNil)
		c.Assert(err, IsNil)
	}
	return m
}

func (s *ZcashSuite) TestZecToZats(c *C) {
	res, err := zec.ZecToUint(19.91065289999999877)
	c.Assert(err, IsNil)
	c.Assert(res.String(), Equals, "1991065290")
}

func (s *ZcashSuite) TestClientCreated(c *C) {
	c.Assert(s.client, NotNil)
	err := zec.ValidateAddress(s.client.nodeAddress.String(), s.client.getChainCfg().Net, common.LatestVersion)
	c.Assert(err, IsNil)
}

func (s *ZcashSuite) TestGetBlock(c *C) {
	block, err := s.client.getBlock(182)
	c.Assert(err, IsNil)
	c.Assert(block.Hash, Equals, "07c7c32a978e9d697fc84b8a2fe8c90d0ab432761a043021fff3eec0851b665b")
	c.Assert(block.Tx, HasLen, 3)
	c.Assert(block.Tx[0].Txid, Equals, "f2e8e3a4163d93265210f03b6e64af4c33417d32af7af7421c8104c6a73dc609")
	c.Assert(block.Tx[1].Txid, Equals, "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9")
}

func (s *ZcashSuite) TestFetchTxs(c *C) {
	var vaultPubKey common.PubKey
	var err error
	if common.CurrentChainNetwork == common.MainNet {
		vaultPubKey, err = common.NewPubKey("mayapub1addwnpepqw0anseu8gqs52equc5phn980d78p2c8q7t2pwl92eg4lflr92hmu9xl2za") // from PubKeys-Mainnet.json
	} else {
		vaultPubKey, err = common.NewPubKey("tmayapub1addwnpepqflvfv08t6qt95lmttd6wpf3ss8wx63e9vf6fvyuj2yy6nnyna5769e5dlr") // from PubKeys.json
	}
	c.Assert(err, IsNil, Commentf(vaultPubKey.String()))
	vaultAddress, err := vaultPubKey.GetAddress(s.client.GetChain())
	c.Assert(err, IsNil)
	vaultAddressString := vaultAddress.String()

	txs, err := s.client.FetchTxs(182, 182)
	c.Assert(err, IsNil)
	c.Assert(txs.Chain, Equals, common.ZECChain)
	c.Assert(txs.Count, Equals, "1")
	c.Assert(txs.TxArray, HasLen, 1)
	c.Assert(txs.TxArray[0].BlockHeight, Equals, int64(182))
	c.Assert(txs.TxArray[0].Tx, Equals, "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9")
	c.Assert(txs.TxArray[0].Sender, Equals, "tmLqsSEy6cDjcTnRUd3ENKu1wWAckuiVUFx")
	c.Assert(txs.TxArray[0].To, Equals, vaultAddressString) // node
	c.Assert(txs.TxArray[0].Coins.Equals(common.Coins{common.NewCoin(common.ZECAsset, cosmos.NewUint(1500000000))}), Equals, true)
	c.Assert(txs.TxArray[0].Gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(1000000))}), Equals, true)
}

func (s *ZcashSuite) TestGetSender(c *C) {
	tx := rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9",
				Vout: 0,
			},
		},
	}
	sender, err := s.client.getSender(&tx)
	c.Assert(err, IsNil)
	c.Assert(sender, Equals, testSnapshotWallets[0].addr) // "tmCtf4gJ8eb8mXh7hBk6DVW2byu41wPo1GN"

	tx.Vin[0].Vout = 1
	sender, err = s.client.getSender(&tx)
	c.Assert(err, IsNil)
	c.Assert(sender, Equals, testSnapshotWallets[1].addr) // "tmLqsSEy6cDjcTnRUd3ENKu1wWAckuiVUFx"
}

func (s *ZcashSuite) TestGetMemo(c *C) {
	tx := rpc.TxVerbose{
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:       "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Hex:       "",
					ReqSigs:   0,
					Type:      "nulldata",
					Addresses: nil,
				},
			},
		},
	}
	memo, err := s.client.getMemo(&tx, -1, false) // height not used for transparent memos
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "thorchain:consolidate")

	tx = rpc.TxVerbose{
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 737761703a6574682e3078633534633135313236393646334541373935366264396144343130383138654563414443466666663a30786335346331353132363936463345413739353662643961443431",
					Type: "nulldata",
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 30383138654563414443466666663a3130303030303030303030",
					Type: "nulldata",
				},
			},
		},
	}
	memo, err = s.client.getMemo(&tx, -1, false)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "swap:eth.0xc54c1512696F3EA7956bd9aD410818eEcADCFfff:0xc54c1512696F3EA7956bd9aD410818eEcADCFfff:10000000000")

	tx = rpc.TxVerbose{
		Vout: []rpc.Vout{},
	}
	memo, err = s.client.getMemo(&tx, -1, false)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "")
}

func mustHexDecode(c *C, s string) []byte {
	bytes, err := hex.DecodeString(s)
	if err != nil {
		c.Assert(err, IsNil)
	}
	return bytes
}

func (s *ZcashSuite) TestExtractShieldedMemoSaplingSuccess(c *C) {
	restoreDecrypt := stubDecryptors(
		func(txBytes, ivk []byte, height uint32, network zec.Network) (string, error) {
			c.Assert(len(txBytes) > 0, Equals, true)
			c.Assert(len(ivk) > 0, Equals, true)
			c.Assert(height, Equals, uint32(101))
			return "  inbound swap  ", nil
		},
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			c.Fatal("orchard decrypt should not be attempted when sapling succeeds")
			return "", nil
		},
	)
	defer restoreDecrypt()

	restoreBridge := s.withShieldedMimir(map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 5,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = true
	s.client.shieldedSaplingIVKBytes = mustHexDecode(c, "abcd")
	s.client.shieldedOrchardIVKBytes = mustHexDecode(c, "1234")
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	tx := rpc.TxVerbose{
		Hex: "deadbeef",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"dummy": true},
		},
	}

	memo, err := s.client.extractShieldedMemo(&tx, 101)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "inbound swap")
	c.Assert(s.client.shieldedTrialsThisBlock, Equals, int64(1))
}

func (s *ZcashSuite) TestExtractShieldedMemoOrchardFallback(c *C) {
	var saplingCalls, orchardCalls int

	restoreDecrypt := stubDecryptors(
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			saplingCalls++
			return "", errors.New("bad ciphertext")
		},
		func(txBytes, ivk []byte, height uint32, network zec.Network) (string, error) {
			orchardCalls++
			c.Assert(len(txBytes) > 0, Equals, true)
			c.Assert(len(ivk) > 0, Equals, true)
			return "orchard decrypt should not run when sapling note detected but memo decrypt failed", nil
		},
	)
	defer restoreDecrypt()

	restoreBridge := s.withShieldedMimir(map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 5,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = true
	s.client.shieldedSaplingIVKBytes = mustHexDecode(c, "abcd")
	s.client.shieldedOrchardIVKBytes = mustHexDecode(c, "d00d")
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	tx := rpc.TxVerbose{
		Hex: "ffee",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"note": "sapling"},
		},
		Orchard: json.RawMessage(`{"actions":[{}]}`),
	}

	memo, err := s.client.extractShieldedMemo(&tx, 202)
	c.Assert(err, NotNil)
	c.Assert(strings.Contains(err.Error(), "fail to decrypt sapling memo: shielded memo decrypt failed: bad ciphertext"), Equals, true)
	c.Assert(memo, Equals, "")
	c.Assert(saplingCalls, Equals, 1)
	c.Assert(orchardCalls, Equals, 0)
	c.Assert(s.client.shieldedTrialsThisBlock, Equals, int64(1))
}

func (s *ZcashSuite) TestExtractShieldedMemoTrialLimit(c *C) {
	var saplingCalls int

	restoreDecrypt := stubDecryptors(
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			saplingCalls++
			return "memo-from-first-attempt", nil
		},
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			c.Fatal("orchard decrypt should not run when sapling already succeeded")
			return "", nil
		},
	)
	defer restoreDecrypt()

	restoreBridge := s.withShieldedMimir(map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 1,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = true
	s.client.shieldedSaplingIVKBytes = mustHexDecode(c, "cafe")
	s.client.shieldedOrchardIVKBytes = mustHexDecode(c, "babe")
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	tx := rpc.TxVerbose{
		Hex: "00ff",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"note": "sapling"},
		},
	}

	memo, err := s.client.extractShieldedMemo(&tx, 303)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "memo-from-first-attempt")
	c.Assert(saplingCalls, Equals, 1)
	c.Assert(s.client.shieldedTrialsThisBlock, Equals, int64(1))

	memo, err = s.client.extractShieldedMemo(&tx, 303)
	c.Assert(err, NotNil)
	c.Assert(memo, Equals, "")
	c.Assert(saplingCalls, Equals, 1)
	c.Assert(strings.Contains(err.Error(), "shielded memo trial limit (1) reached for current block; skipping additional shielded outputs"), Equals, true)
}

func (s *ZcashSuite) TestExtractShieldedMemoMissingIVK(c *C) {
	restoreDecrypt := stubDecryptors(
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			c.Fatal("sapling decrypt should not be attempted without IVK")
			return "", nil
		},
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			c.Fatal("orchard decrypt should not be attempted without IVK")
			return "", nil
		},
	)
	defer restoreDecrypt()

	inboundMissingIVK := cloneInboundAddress(s.defaultShieldedInbound)
	if inboundMissingIVK.ShieldedMemoConfig != nil {
		cfg := openapi.NewShieldedMemoConfig(true)
		if inboundMissingIVK.ShieldedMemoConfig.HasUnifiedAddress() {
			cfg.SetUnifiedAddress(inboundMissingIVK.ShieldedMemoConfig.GetUnifiedAddress())
		}
		inboundMissingIVK.SetShieldedMemoConfig(*cfg)
	}

	restoreBridge := s.withShieldedBridgeOverrides(inboundMissingIVK, map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 2,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = true
	s.client.shieldedSaplingIVKBytes = nil
	s.client.shieldedOrchardIVKBytes = nil
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	tx := rpc.TxVerbose{
		Hex: "bead",
		VShieldedOutput: []interface{}{
			map[string]interface{}{},
		},
		Orchard: json.RawMessage(`[{"dummy":0}]`),
	}

	// missing IVK - should return error
	memo, err := s.client.extractShieldedMemo(&tx, 404)
	c.Assert(err, NotNil)
	c.Assert(memo, Equals, "")
	c.Assert(strings.Contains(
		err.Error(),
		"fail to refresh shielded memo configuration: fail to derive IVKs from UIVK in shielded_memo_config: incomplete configuration of inbound shielded_memo_config for ZEC, shieldedMemoUA"),
		Equals, true,
	)
}

func (s *ZcashSuite) TestGetMemoShieldedFallback(c *C) {
	restoreDecrypt := stubDecryptors(
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			return "  shielded memo  ", nil
		},
		func([]byte, []byte, uint32, zec.Network) (string, error) {
			return "", nil
		},
	)
	defer restoreDecrypt()

	restoreBridge := s.withShieldedMimir(map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 3,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = true
	s.client.shieldedSaplingIVKBytes = mustHexDecode(c, "ffff")
	s.client.shieldedOrchardIVKBytes = mustHexDecode(c, "eeee")
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	tx := rpc.TxVerbose{
		Hex: "0102",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"shielded": true},
		},
	}

	memo, err := s.client.getMemo(&tx, 505, false)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, "shielded memo")
}

func (s *ZcashSuite) TestExtractShieldedMemoRealSaplingTx(c *C) {
	network := s.client.getChainCfg().Net
	if network != zec.NetworkRegtest {
		c.Skip("shielded memo fixture only available for regtest network")
	}
	info, err := zec.DeriveInboundShieldedInfo("letter advice cage absurd amount doctor acoustic avoid letter advice cage above", network)
	c.Assert(err, IsNil)
	inbound := openapi.NewInboundAddress(false)
	inbound.SetChain(common.ZECChain.String())
	cfg := openapi.NewShieldedMemoConfig(true)
	cfg.SetUnifiedAddress(info.Ua)
	cfg.SetUivk(info.Uivk)
	inbound.ShieldedMemoConfig = cfg

	restoreBridge := s.withShieldedBridgeOverrides(inbound, map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 10,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = false
	s.client.shieldedMemoUA = ""
	s.client.shieldedUIVK = ""
	s.client.shieldedSaplingIVKBytes = nil
	s.client.shieldedOrchardIVKBytes = nil
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	mocknetSaplingMemo := "=:ETH.ETH:0x5ce8c5b69efb8710a20d87c3b1e73e15dc9a776f"
	fixture := "../../../../test/fixtures/zcash/mocknet_sapling_tx.hex"
	var mocknetSaplingTxHex []byte
	mocknetSaplingTxHex, err = os.ReadFile(fixture)
	if err != nil {
		c.Fatal(err)
	}

	tx := rpc.TxVerbose{
		Hex: string(mocknetSaplingTxHex),
		VShieldedOutput: []interface{}{
			map[string]interface{}{"note": true},
		},
	}

	memo, err := s.client.extractShieldedMemo(&tx, 0)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, mocknetSaplingMemo)
	c.Assert(s.client.shieldedMemoEnabled, Equals, true)
	c.Assert(s.client.shieldedSaplingIVKBytes, DeepEquals, mustHexDecode(c, info.SaplingIvk))
	c.Assert(s.client.shieldedOrchardIVKBytes, DeepEquals, mustHexDecode(c, info.OrchardIvk))
	c.Assert(s.client.shieldedTrialsThisBlock, Equals, int64(1))

	memo, err = s.client.getMemo(&tx, 0, false)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, mocknetSaplingMemo)
}

func (s *ZcashSuite) TestExtractShieldedMemoRealOrchardTx(c *C) {
	network := s.client.getChainCfg().Net
	info, err := zec.DeriveInboundShieldedInfo("letter advice cage absurd amount doctor acoustic avoid letter advice cage above", network)
	c.Assert(err, IsNil)
	inbound := openapi.NewInboundAddress(false)
	inbound.SetChain(common.ZECChain.String())
	cfg := openapi.NewShieldedMemoConfig(true)
	cfg.SetUnifiedAddress(info.Ua)
	cfg.SetUivk(info.Uivk)
	inbound.ShieldedMemoConfig = cfg

	restoreBridge := s.withShieldedBridgeOverrides(inbound, map[string]int64{
		constants.ZECShieldedMemoEnabled.String():         1,
		constants.ZECMaxTrialDecryptionsPerBlock.String(): 10,
	})
	defer restoreBridge()

	s.client.shieldedMemoEnabled = false
	s.client.shieldedMemoUA = ""
	s.client.shieldedUIVK = ""
	s.client.shieldedSaplingIVKBytes = nil
	s.client.shieldedOrchardIVKBytes = nil
	s.client.shieldedTrialsThisBlock = 0
	s.client.lastShieldedTrialHeight = 0

	mocknetOrchardMemo := "=:MAYA.CACAO:tmaya1p3pm60jxtqvr6zvlw97l2ef5rm6cn8nfru4xmq"
	fixture := "../../../../test/fixtures/zcash/mocknet_orchard_tx.hex"

	var mocknetOrchardTxHex []byte
	mocknetOrchardTxHex, err = os.ReadFile(fixture)
	if err != nil {
		c.Fatal(err)
	}
	tx := rpc.TxVerbose{
		Hex: string(mocknetOrchardTxHex),
		Orchard: json.RawMessage(`{
			"actions": [
				{}
			]
		}`),
	}

	memo, err := s.client.extractShieldedMemo(&tx, 0)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, mocknetOrchardMemo)
	c.Assert(s.client.shieldedMemoEnabled, Equals, true)
	c.Assert(s.client.shieldedSaplingIVKBytes, DeepEquals, mustHexDecode(c, info.SaplingIvk))
	c.Assert(s.client.shieldedOrchardIVKBytes, DeepEquals, mustHexDecode(c, info.OrchardIvk))
	c.Assert(s.client.shieldedTrialsThisBlock, Equals, int64(1))

	memo, err = s.client.getMemo(&tx, 0, false)
	c.Assert(err, IsNil)
	c.Assert(memo, Equals, mocknetOrchardMemo)
}

func (s *ZcashSuite) TestIgnoreTx(c *C) {
	var currentHeight int64 = 100

	// tx with LockTime later than current height, so should be ignored
	tx := rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.12345678,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:       "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
					Type:      "nulldata",
				},
			},
		},
		LockTime: uint32(currentHeight) + 1,
	}
	ignored, _ := s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// tx with LockTime equal to current height, so should not be ignored
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.12345678,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:       "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
					Type:      "nulldata",
				},
			},
		},
		LockTime: uint32(currentHeight),
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// valid tx that will NOT be ignored
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.12345678,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:       "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
					Type:      "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// invalid tx missing Vout
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// invalid tx missing vout[0].Value == no coins
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// invalid tx missing vin[0].Txid means coinbase
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// invalid tx missing vin
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// invalid tx multiple vout[0].Addresses
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// invalid tx > 2 vout with coins we only expect 2 max
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// valid tx == 2 vout with coins, 1 to vault, 1 with change back to user
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// memo at first output should not ignore
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// memo in the middle , should not ignore
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// invalid, no vin, tx == 2 vout with coins, 1 to vault, 1 with change back to user
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// Fully Shielded Z-to-Z (Sapling) - should ignore
	tx = rpc.TxVerbose{
		Vin:  []rpc.Vin{},  // No transparent inputs
		Vout: []rpc.Vout{}, // No transparent outputs
		// Sapling fields are populated, indicating shielded activity.
		VShieldedSpend:  []interface{}{"some_spend_data"},
		VShieldedOutput: []interface{}{"some_output_data"},
		// Orchard and Sprout fields are empty/nil
		Orchard:    nil,
		Vjoinsplit: nil,
	}

	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	asgards, err := s.client.getAsgardAddresses()
	c.Assert(err, IsNil)
	c.Assert(len(asgards) > 0, Equals, true)
	asgard := asgards[0].String()

	// Unshielding Z-to-T (Orchard to Transparent) - no memo - should accept
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{}, // No transparent inputs
		Vout: []rpc.Vout{ // Has a transparent output
			{
				Value: 1.23,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{asgard},
				},
			},
		},
		// Sapling fields are empty
		VShieldedSpend:  []interface{}{},
		VShieldedOutput: []interface{}{},
		// The Orchard field contains a JSON object with an "actions" array,
		// which represents shielded inputs/outputs from the Orchard pool.
		Orchard: json.RawMessage(`{
			"actions": [
				{ "cv": "...", "nullifier": "...", "rk": "...", "proof": "..." }
			],
			"flags": "...",
			"valueBalance": "...",
			"anchor": "..."
		}`),
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// Sprout Tx - should ignore
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						asgard,
					},
				},
			},
			{
				Value: 0.1234565,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{
						"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6",
					},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
		// The Vjoinsplit field is populated, which is unique to Sprout.
		Vjoinsplit: []interface{}{"some_joinsplit_data"},
		// All other shielded fields are empty.
		VShieldedSpend:  nil,
		VShieldedOutput: nil,
		Orchard:         nil,
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// Sapling-to-Transparent (Z-to-T) Deposit to Asgard & has memo - should accept
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{}, // No transparent inputs
		Vout: []rpc.Vout{
			{
				Value: 10.123,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{asgard},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Type: "nulldata",
					Asm:  "OP_RETURN 6d656d6f...",
				},
			},
		},
		// Sapling spend data is present.
		VShieldedSpend: []interface{}{"some_sapling_spend_data"},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// Orchard-to-Transparent (Z-to-T) Deposit to Asgard & has memo - should accept
	tx = rpc.TxVerbose{
		Txid: "txid_orchard_to_asgard",
		Vin:  []rpc.Vin{},
		Vout: []rpc.Vout{
			{
				Value: 5.0,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{asgard},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Type: "nulldata",
					Asm:  "OP_RETURN 6d656d6f...",
				},
			},
		},
		// Orchard field is populated with actions, indicating a shielded component.
		Orchard: json.RawMessage(`{"actions": [{"cv": "..."}]}`),
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)

	// Fully Shielded Z-to-Z Transaction (Sapling or Orchard) - should ignore
	tx = rpc.TxVerbose{
		Txid:            "txid_fully_shielded_z2z",
		Vin:             []rpc.Vin{},
		Vout:            []rpc.Vout{}, // Crucially, there are no transparent outputs.
		VShieldedSpend:  []interface{}{"some_spend_data"},
		VShieldedOutput: []interface{}{"some_shielded_output_data"},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// Shielded-to-Transparent (Z-to-T) to an External Address - should ignore
	tx = rpc.TxVerbose{
		Txid: "txid_unshield_to_external",
		Vin:  []rpc.Vin{},
		Vout: []rpc.Vout{
			{
				Value: 2.5,
				ScriptPubKey: rpc.ScriptPubKey{
					// This is a regular user address, not a vault.
					Addresses: []string{"t1_some_external_address"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Type: "nulldata",
					Asm:  "OP_RETURN 6d656d6f...",
				},
			},
		},
		VShieldedSpend: []interface{}{"some_spend_data"},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, true)

	// expect: accepted; memo parsed as consolidate; getOutput(consolidate=true) allows receiver==sender
	tx = rpc.TxVerbose{
		Txid: "tx-consolidate",
		Vin: []rpc.Vin{
			{Txid: "prevtx-asgard", Vout: 0},
		},
		Vout: []rpc.Vout{
			{ // self to Asgard
				Value:        5.0,
				ScriptPubKey: rpc.ScriptPubKey{Addresses: []string{asgard}},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	ignored, _ = s.client.ignoreTx(&tx, currentHeight)
	c.Assert(ignored, Equals, false)
}

func (s *ZcashSuite) TestGetGas(c *C) {
	// vin[0] returns value 0.05020000
	tx := rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.01234567,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"XuhjXrjKBJumufDkPFP9heunnMrgXoHoqx"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm: "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
				},
			},
		},
	}
	gas, err := s.client.getGas(&tx)
	c.Assert(err, IsNil)
	c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(1498765433))}), Equals, true)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9",
				Vout: 0,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				Value: 0.00496556,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm: "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
				},
			},
		},
	}
	gas, err = s.client.getGas(&tx)
	c.Assert(err, IsNil)
	c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(1499308060))}), Equals, true)

	// Transparent + Sapling value balance
	// vin[0] = 15.0 ZEC (from fixture tx-eaa3.json)
	// vout sum = 0.01234567 ZEC
	// sapling valueBalanceZat = +200_000_000 (2.0 ZEC moving to shielded)
	// fee = 1_500_000_000 - 1_234_567 - 200_000_000 = 1_298_765_433 zats
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9", Vout: 0},
		},
		Vout: []rpc.Vout{
			{Value: 0.01234567, ScriptPubKey: rpc.ScriptPubKey{Addresses: []string{"XuhjXrjKBJumufDkPFP9heunnMrgXoHoqx"}}},
			{ScriptPubKey: rpc.ScriptPubKey{Asm: "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465"}},
		},
		ValueBalanceZat: 200_000_000,
	}
	gas, err = s.client.getGas(&tx)
	c.Assert(err, IsNil)
	c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(1_298_765_433))}), Equals, true)

	// Transparent + Orchard value balance
	// orchard valueBalanceZat = +300_000_000 (3.0 ZEC moving to shielded)
	// fee = 1_500_000_000 - 1_234_567 - 300_000_000 = 1_198_765_433 zats
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9", Vout: 0},
		},
		Vout: []rpc.Vout{
			{Value: 0.01234567, ScriptPubKey: rpc.ScriptPubKey{Addresses: []string{"XuhjXrjKBJumufDkPFP9heunnMrgXoHoqx"}}},
			{ScriptPubKey: rpc.ScriptPubKey{Asm: "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465"}},
		},
		Orchard: json.RawMessage(`{"actions":[{}],"valueBalanceZat":300000000}`),
	}
	gas, err = s.client.getGas(&tx)
	c.Assert(err, IsNil)
	c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(1_198_765_433))}), Equals, true)

	// Transparent + Sapling + Orchard value balances
	// sapling = +200_000_000, orchard = +300_000_000
	// fee = 1_500_000_000 - 1_234_567 - 500_000_000 = 998_765_433 zats
	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9", Vout: 0},
		},
		Vout: []rpc.Vout{
			{Value: 0.01234567, ScriptPubKey: rpc.ScriptPubKey{Addresses: []string{"XuhjXrjKBJumufDkPFP9heunnMrgXoHoqx"}}},
			{ScriptPubKey: rpc.ScriptPubKey{Asm: "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465"}},
		},
		ValueBalanceZat: 200_000_000,
		Orchard:         json.RawMessage(`{"actions":[{}],"valueBalanceZat":300000000}`),
	}
	gas, err = s.client.getGas(&tx)
	c.Assert(err, IsNil)
	c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(998_765_433))}), Equals, true)
}

// TestGetGas_RealFixtures verifies getGas against real-world decoded transactions
// captured from public explorers, using fixtures placed under test/fixtures/zcash.
func (s *ZcashSuite) TestGetGas_RealFixtures(c *C) {
	// Orchard-only example (no transparent inputs)
	// real tx:
	// https://api.blockchair.com/zcash/raw/transaction/8f41c0bccd08abd9b086a6a1c26ee0a062492a08db89122f4b4c298957cef2a3
	{
		fp := "../../../../test/fixtures/zcash/tx-orchard-real.json"
		fx, err := os.ReadFile(fp)
		c.Assert(err, IsNil)
		var tx rpc.TxVerbose
		c.Assert(json.Unmarshal(fx, &tx), IsNil)
		c.Assert(tx.HasOrchard(), Equals, true)
		gas, err := s.client.getGas(&tx)
		c.Assert(err, IsNil)
		// Expected amount in zats:
		// Inputs: 0 zats
		// Outputs: sum(vout) = 3.75309760 ZEC => 375_309_760 zats
		// orchard.valueBalanceZat = -375_324_760 zats
		// fee = |orchard.valueBalanceZat| - sum(vout) = 375_324_760 - 375_309_760 = 15_000 zats
		c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, cosmos.NewUint(15_000))}), Equals, true)
	}

	// Sapling-only example with transparent inputs
	// real tx:
	// https://api.blockchair.com/zcash/raw/transaction/63679fc7f9628bc5065636813ee6adbe89f6dfdf3635524ac0792b344a9fd588
	{
		fp := "../../../../test/fixtures/zcash/tx-sapling-real.json"
		fx, err := os.ReadFile(fp)
		c.Assert(err, IsNil)
		var tx rpc.TxVerbose
		c.Assert(json.Unmarshal(fx, &tx), IsNil)
		c.Assert(tx.HasSapling(), Equals, true)
		c.Assert(tx.HasOrchard(), Equals, false)
		gas, err := s.client.getGas(&tx)
		c.Assert(err, IsNil)

		// Expected amount in zats:
		// Inputs: 200.64298 + 16.49343 = 217.13641 ZEC => 21_713_641_000 zats
		// Outputs: sum(vout) = 0.00541 ZEC => 541_000 zats
		// Sapling valueBalanceZat = 21_713_000_000 zats
		// fee = (21_713_641_000 - 541_000) - 21_713_000_000 = 100_000 zats
		expected := cosmos.NewUint(100_000)
		c.Assert(gas.Equals(common.Gas{common.NewCoin(common.ZECAsset, expected)}), Equals, true)
	}
}

func (s *ZcashSuite) TestGetChain(c *C) {
	chain := s.client.GetChain()
	c.Assert(chain, Equals, common.ZECChain)
}

func (s *ZcashSuite) TestOnObservedTxIn(c *C) {
	pkey := types2.GetRandomPubKey()
	txIn := types.TxIn{
		Count: "1",
		Chain: common.ZECChain,
		TxArray: []*types.TxInItem{
			{
				BlockHeight: 1,
				Tx:          "31f8699ce9028e9cd37f8a6d58a79e614a96e3fdd0f58be5fc36d2d95484716f",
				Sender:      "bc1q2gjc0rnhy4nrxvuklk6ptwkcs9kcr59mcl2q9j",
				To:          "bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
				Coins: common.Coins{
					common.NewCoin(common.ZECAsset, cosmos.NewUint(123456789)),
				},
				Memo:                "MEMO",
				ObservedVaultPubKey: pkey,
			},
		},
	}
	blockMeta := utxo.NewBlockMeta("000000001ab8a8484eb89f04b87d90eb88e2cbb2829e84eb36b966dcb28af90b", 1, "00000000ffa57c95f4f226f751114e9b24fdf8dbe2dbc02a860da9320bebd63e")
	c.Assert(s.client.temporalStorage.SaveBlockMeta(blockMeta.Height, blockMeta), IsNil)
	s.client.OnObservedTxIn(*txIn.TxArray[0], 1)
	blockMeta, err := s.client.temporalStorage.GetBlockMeta(1)
	c.Assert(err, IsNil)
	c.Assert(blockMeta, NotNil)

	txIn = types.TxIn{
		Count: "1",
		Chain: common.ZECChain,
		TxArray: []*types.TxInItem{
			{
				BlockHeight: 2,
				Tx:          "24ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Sender:      "bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
				To:          "bc1q2gjc0rnhy4nrxvuklk6ptwkcs9kcr59mcl2q9j",
				Coins: common.Coins{
					common.NewCoin(common.ZECAsset, cosmos.NewUint(123456)),
				},
				Memo:                "MEMO",
				ObservedVaultPubKey: pkey,
			},
		},
	}
	blockMeta = utxo.NewBlockMeta("000000001ab8a8484eb89f04b87d90eb88e2cbb2829e84eb36b966dcb28af90b", 2, "00000000ffa57c95f4f226f751114e9b24fdf8dbe2dbc02a860da9320bebd63e")
	c.Assert(s.client.temporalStorage.SaveBlockMeta(blockMeta.Height, blockMeta), IsNil)
	s.client.OnObservedTxIn(*txIn.TxArray[0], 2)
	blockMeta, err = s.client.temporalStorage.GetBlockMeta(2)
	c.Assert(err, IsNil)
	c.Assert(blockMeta, NotNil)

	txIn = types.TxIn{
		Count: "2",
		Chain: common.ZECChain,
		TxArray: []*types.TxInItem{
			{
				BlockHeight: 3,
				Tx:          "44ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Sender:      "bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
				To:          "bc1q2gjc0rnhy4nrxvuklk6ptwkcs9kcr59mcl2q9j",
				Coins: common.Coins{
					common.NewCoin(common.ZECAsset, cosmos.NewUint(12345678)),
				},
				Memo:                "MEMO",
				ObservedVaultPubKey: pkey,
			},
			{
				BlockHeight: 3,
				Tx:          "54ed2d26fd5d4e0e8fa86633e40faf1bdfc8d1903b1cd02855286312d48818a2",
				Sender:      "bc1q0s4mg25tu6termrk8egltfyme4q7sg3h0e56p3",
				To:          "bc1q2gjc0rnhy4nrxvuklk6ptwkcs9kcr59mcl2q9j",
				Coins: common.Coins{
					common.NewCoin(common.ZECAsset, cosmos.NewUint(123456)),
				},
				Memo:                "MEMO",
				ObservedVaultPubKey: pkey,
			},
		},
	}
	blockMeta = utxo.NewBlockMeta("000000001ab8a8484eb89f04b87d90eb88e2cbb2829e84eb36b966dcb28af90b", 3, "00000000ffa57c95f4f226f751114e9b24fdf8dbe2dbc02a860da9320bebd63e")
	c.Assert(s.client.temporalStorage.SaveBlockMeta(blockMeta.Height, blockMeta), IsNil)
	for _, item := range txIn.TxArray {
		s.client.OnObservedTxIn(*item, 3)
	}

	blockMeta, err = s.client.temporalStorage.GetBlockMeta(3)
	c.Assert(err, IsNil)
	c.Assert(blockMeta, NotNil)
}

func (s *ZcashSuite) TestGetOutput(c *C) {
	vaultAddressString := s.mustGetDefaultVaultAddress(c)

	tx := rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835"},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	out, decInfo, err := s.client.getOutput(vaultAddressString, &tx, false, 0)
	c.Assert(err, IsNil)
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, "tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835")
	c.Assert(out.Value, Equals, 1.49655603)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835"},
				},
			},
		},
	}
	out, decInfo, err = s.client.getOutput(vaultAddressString, &tx, false, 0)
	c.Assert(err, IsNil)
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, "tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835")
	c.Assert(out.Value, Equals, 1.49655603)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835"},
				},
			},
		},
	}
	out, decInfo, err = s.client.getOutput(vaultAddressString, &tx, false, 0)
	c.Assert(err, IsNil)
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, "tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835")
	c.Assert(out.Value, Equals, 1.49655603)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835"},
				},
			},
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	out, decInfo, err = s.client.getOutput(vaultAddressString, &tx, false, 0)
	c.Assert(err, IsNil)
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, "tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835")
	c.Assert(out.Value, Equals, 1.49655603)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
		},
	}
	out, decInfo, err = s.client.getOutput(vaultAddressString, &tx, true, 0)
	c.Assert(err, IsNil)
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, vaultAddressString)
	c.Assert(out.Value, Equals, 1.49655603)

	tx = rpc.TxVerbose{
		Vin: []rpc.Vin{
			{
				Txid: "5b0876dcc027d2f0c671fc250460ee388df39697c3ff082007b6ddd9cb9a7513",
				Vout: 1,
			},
		},
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Asm:  "OP_RETURN 74686f72636861696e3a636f6e736f6c6964617465",
					Type: "nulldata",
				},
			},
			{
				Value: 0.00195384,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{"tb1qkq7weysjn6ljc2ywmjmwp8ttcckg8yyxjdz5k6"},
				},
			},
			{
				Value: 1.49655603,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddressString},
				},
			},
		},
	}
	out, decInfo, err = s.client.getOutput("tb1qj08ys4ct2hzzc2hcz6h2hgrvlmsjynaw43s835", &tx, false, 0)
	c.Assert(err, IsNil, Commentf(vaultAddressString))
	c.Assert(decInfo, IsNil)
	c.Assert(out.ScriptPubKey.Addresses[0], Equals, vaultAddressString)
	c.Assert(out.Value, Equals, 1.49655603)
}

func (s *ZcashSuite) TestGetOutputShieldedFallback(c *C) {
	const height = 77
	vaultAddress := s.mustGetDefaultVaultAddress(c)
	shieldedAddr := "zregtestsapling1qpluxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxp5k"
	amount := uint64(5) * uint64(zec.ZatoshisPerZEC)
	restore := stubShieldedOutputDecryptor(func(txBytes []byte, network zec.Network, minedHeight uint32) ([]zec.DecryptedShieldedOutput, error) {
		c.Assert(len(txBytes) > 0, Equals, true)
		c.Assert(network, Equals, s.client.getChainCfg().Net)
		c.Assert(minedHeight, Equals, uint32(height))
		return []zec.DecryptedShieldedOutput{{
			Pool:    zec.ShieldedPoolOrchard,
			Address: shieldedAddr,
			Amount:  amount,
			Memo:    "  shielded memo  ",
		}}, nil
	})
	defer restore()

	tx := rpc.TxVerbose{
		Txid: "test-shielded-fallback",
		Hex:  "deadbeef",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"note": true},
		},
		Vout: []rpc.Vout{
			{
				Value: 1.25,
				ScriptPubKey: rpc.ScriptPubKey{
					Addresses: []string{vaultAddress},
				},
			},
		},
	}

	out, info, err := s.client.getOutput(vaultAddress, &tx, false, height)
	c.Assert(err, IsNil)
	c.Assert(info, NotNil)
	c.Assert(info.address, Equals, shieldedAddr)
	c.Assert(info.amount, Equals, amount)
	c.Assert(info.memo, Equals, "shielded memo")
	c.Assert(out.ScriptPubKey.Type, Equals, "shielded")
	c.Assert(out.ScriptPubKey.Addresses, DeepEquals, []string{shieldedAddr})
	expectedValue := float64(amount) / float64(zec.ZatoshisPerZEC)
	c.Assert(out.Value, Equals, expectedValue)
}

func (s *ZcashSuite) TestGetOutputMultiShieldedSelectFirst(c *C) {
	const height = 88
	vaultAddress := s.mustGetDefaultVaultAddress(c)
	s.client.asgardCache.Store(&utxo.AsgardCache{
		Addresses: []common.Address{common.Address(vaultAddress)},
		FetchedAt: time.Now(),
	})

	shieldedAddr := "zregtestsapling1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqy8h73kr"
	amount := uint64(9) * uint64(zec.ZatoshisPerZEC)

	restore := stubShieldedOutputDecryptor(func(txBytes []byte, network zec.Network, minedHeight uint32) ([]zec.DecryptedShieldedOutput, error) {
		c.Assert(len(txBytes) > 0, Equals, true)
		c.Assert(network, Equals, s.client.getChainCfg().Net)
		c.Assert(minedHeight, Equals, uint32(height))
		return []zec.DecryptedShieldedOutput{
			{
				Pool:    zec.ShieldedPoolOrchard,
				Address: shieldedAddr,
				Amount:  amount,
				Memo:    "  customer memo  ",
			},
			{
				Pool:    zec.ShieldedPoolSapling,
				Address: vaultAddress,
				Amount:  uint64(1) * uint64(zec.ZatoshisPerZEC),
				Memo:    "",
			},
		}, nil
	})
	defer restore()

	tx := rpc.TxVerbose{
		Txid: "multi-shielded",
		Hex:  "feedbeef",
		VShieldedOutput: []interface{}{
			map[string]interface{}{"sapling": true},
		},
	}

	out, info, err := s.client.getOutput(vaultAddress, &tx, false, height)
	c.Assert(err, IsNil)
	c.Assert(info, NotNil)
	c.Assert(info.address, Equals, shieldedAddr)
	c.Assert(info.amount, Equals, amount)
	c.Assert(info.memo, Equals, "customer memo")
	c.Assert(out.ScriptPubKey.Type, Equals, "shielded")
	c.Assert(out.ScriptPubKey.Addresses, DeepEquals, []string{shieldedAddr})
	expectedValue := float64(amount) / float64(zec.ZatoshisPerZEC)
	c.Assert(out.Value, Equals, expectedValue)
}

func (s *ZcashSuite) TestGetTxInShieldedMemoOverridesTransparent(c *C) {
	sender := testSnapshotWallets[0].addr
	s.client.asgardCache.Store(&utxo.AsgardCache{
		Addresses: []common.Address{common.Address(sender)},
		FetchedAt: time.Now(),
	})

	shieldedAddr := "zregtestsapling1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqd8u4kz"
	amount := uint64(7) * uint64(zec.ZatoshisPerZEC)

	restore := stubShieldedOutputDecryptor(func([]byte, zec.Network, uint32) ([]zec.DecryptedShieldedOutput, error) {
		return []zec.DecryptedShieldedOutput{{
			Pool:    zec.ShieldedPoolSapling,
			Address: shieldedAddr,
			Amount:  amount,
			Memo:    "  correct shielded memo  ",
		}}, nil
	})
	defer restore()

	tx := rpc.TxVerbose{
		Txid: "shielded-memo-override",
		Hex:  "beadfeed",
		Vin: []rpc.Vin{
			{
				Txid: "eaa37079406851ba2269a213f2e75c78950d1e8f44eb593f5ee1ea46f7f0cfd9",
				Vout: 0,
			},
		},
		VShieldedOutput: []interface{}{
			map[string]interface{}{"sapling": true},
		},
		Vout: []rpc.Vout{
			{
				ScriptPubKey: rpc.ScriptPubKey{
					Type: "nulldata",
					Asm:  "OP_RETURN 746573742d6572726f6e656f7573",
				},
			},
			{
				Value: 0.75,
				ScriptPubKey: rpc.ScriptPubKey{
					Type:      "pubkeyhash",
					Hex:       "76a91422db56f1d0f603ca56d85c2cb7b65d18c2802d1488ac",
					Addresses: []string{sender},
				},
			},
		},
	}

	txIn, err := s.client.getTxIn(&tx, 99)
	c.Assert(err, IsNil)
	c.Assert(txIn, NotNil)
	c.Assert(txIn.Sender, Equals, sender)
	c.Assert(txIn.To, Equals, shieldedAddr)
	c.Assert(txIn.Memo, Equals, "correct shielded memo")
	c.Assert(txIn.Coins, HasLen, 1)
	c.Assert(txIn.Coins[0].Amount.Equal(cosmos.NewUint(amount)), Equals, true)
}

func (s *ZcashSuite) TestDecryptShieldedOutputsFixtures(c *C) {
	fixtures := []struct {
		path string
		pool zec.ShieldedPool
	}{
		{filepath.Join("..", "..", "..", "..", "test", "fixtures", "zcash", "decrypt_sapling.json"), zec.ShieldedPoolSapling},
		{filepath.Join("..", "..", "..", "..", "test", "fixtures", "zcash", "decrypt_orchard.json"), zec.ShieldedPoolOrchard},
	}

	found := false
	for _, cfg := range fixtures {
		fix, err := loadDecryptFixtureFile(cfg.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			c.Fatalf("failed to load %s: %v", cfg.path, err)
		}
		txBytes, err := hex.DecodeString(fix.TxHex)
		c.Assert(err, IsNil)
		assertDecryptFixture(c, txBytes, fix, cfg.pool)
		found = true
	}

	if !found {
		c.Skip("no decrypt fixtures available")
	}
}

type decryptFixture struct {
	TxHex   string `json:"tx_hex"`
	Height  uint32 `json:"height"`
	Address string `json:"address"`
	Memo    string `json:"memo"`
	Amount  uint64 `json:"amount"`
}

func loadDecryptFixtureFile(path string) (decryptFixture, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return decryptFixture{}, err
	}
	var fix decryptFixture
	if err := json.Unmarshal(data, &fix); err != nil {
		return decryptFixture{}, err
	}
	return fix, nil
}

func assertDecryptFixture(c *C, tx []byte, fix decryptFixture, pool zec.ShieldedPool) {
	outputs, err := zec.DecryptShieldedOutputs(tx, zec.NetworkRegtest, fix.Height)
	c.Assert(err, IsNil)
	c.Assert(outputs, HasLen, 1)
	out := outputs[0]
	c.Assert(out.Pool, Equals, pool)
	if fix.Address != "" {
		c.Assert(out.Address, Equals, fix.Address)
	}
	if fix.Memo != "" {
		c.Assert(out.Memo, Equals, fix.Memo)
	}
	if fix.Amount != 0 {
		c.Assert(out.Amount, Equals, fix.Amount)
	}
}
