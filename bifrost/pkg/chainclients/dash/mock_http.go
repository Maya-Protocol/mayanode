package dash

import (
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"net/http"
	"strings"

	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	. "gopkg.in/check.v1"
)

type dashHttpMocker struct {
	overrides    map[string]http.HandlerFunc
	requestCount int
}

type jsonmap map[string]interface{}

func (m *dashHttpMocker) reset() {
	m.overrides = nil
	m.requestCount = 0
}

func (m *dashHttpMocker) overrideHandler(method string, handler http.HandlerFunc) {
	if m.overrides == nil {
		m.overrides = make(map[string]http.HandlerFunc)
	}
	if handler == nil {
		delete(m.overrides, method)
	} else {
		m.overrides[method] = handler
	}
}

func (m *dashHttpMocker) mockHttpResponses(c *C) http.HandlerFunc {
	return func(rw http.ResponseWriter, req *http.Request) {
		m.requestCount++
		fixture := func(path string) {
			content, err := ioutil.ReadFile("../../../../test/fixtures" + path)
			if err != nil {
				c.Fatal(err)
			}
			rw.Header().Set("Content-Type", "application/json")
			if _, err := rw.Write(content); err != nil {
				c.Fatal(err)
			}
		}
		mockDashNodeResponse := func() {
			r := struct {
				Method string        `json:"method"`
				Params []interface{} `json:"params"`
			}{}

			reqBody, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(strings.NewReader(string(reqBody)))
			err := json.NewDecoder(io.NopCloser(strings.NewReader(string(reqBody)))).Decode(&r)
			c.Assert(err, IsNil)

			if m.overrides != nil {
				if handler, hasOverride := m.overrides[r.Method]; hasOverride {
					rw.Header().Set("Content-Type", "application/json")
					handler(rw, req)
					return
				}
			}

			switch r.Method {
			case "createwallet":
				fixture("/dash/createwallet.json")
			case "getnetworkinfo":
				fixture("/dash/getnetworkinfo.json")
			case "getblockhash":
				fixture("/dash/blockhash.json")
			case "getbestblockhash":
				fixture("/dash/getbestblockhash.json")
			case "getblock":
				verbosity := "0"
				if len(r.Params) >= 2 {
					verbosity = fmt.Sprintf("%v", r.Params[1])
				}
				switch verbosity {
				case "2":
					fixture("/dash/block_verbose.json")
				default:
					fixture("/dash/block.json")
				}
			case "getrawtransaction":
				txid := ""
				if len(r.Params) >= 1 {
					txid = fmt.Sprintf("%v", r.Params[0])
				}
				fixtureTxids := []string{"5da7", "5e6d", "8b3e", "9d34", "937c", "f3fc"}
				for _, fixtureTxid := range fixtureTxids {
					if strings.HasPrefix(txid, fixtureTxid) {
						fixture("/dash/tx-" + fixtureTxid + ".json")
						return
					}
				}
				fixture("/dash/tx.json")
			case "getblockcount":
				fixture("/dash/blockcount.json")
			case "importaddress":
				fixture("/dash/importaddress.json")
			case "getrawmempool":
				fixture("/dash/getrawmempool.json")
			case "getmempoolentry":
				fixture("/dash/getmempoolentry.json")
			case "getblockstats":
				fixture("/dash/blockstats.json")
			case "sendrawtransaction":
				fixture("/dash/sendrawtransaction.json")
			case "estimatesmartfee":
				fixture("/dash/estimatesmartfee.json")
			case "listunspent":
				fixture("/dash/listunspent.json")
			case "getblockchaininfo":
				fixture("/dash/blockchaininfo.json")
			default:
				c.Fatalf("Dash node response for method '%s' has not been mocked.", r.Method)
			}
		}

		mockThorchainResponse := func() {
			switch {
			case req.RequestURI == "/mayachain/lastblock":
				fixture("/endpoints/lastblock/dash.json")

			case req.RequestURI == "/mayachain/mimir/key/MaxUTXOsToSpend":
				_, err := rw.Write([]byte(`-1`))
				c.Assert(err, IsNil)

			case req.RequestURI == "/txs":
				response, _ := json.Marshal(jsonmap{
					"height": "1",
					"txhash": "AAAA000000000000000000000000000000000000000000000000000000000000",
					"logs": []jsonmap{
						{
							"success": "true",
							"log":     "",
						},
					},
				})
				_, err := rw.Write(response)
				c.Assert(err, IsNil)

			case req.RequestURI == "/mayachain/vaults/tmayapub1addwnpepqwznsrgk2t5vn2cszr6ku6zned6tqxknugzw3vhdcjza284d7djp59sf99q/signers":
				_, err := rw.Write([]byte("[]"))
				c.Assert(err, IsNil)

			case req.RequestURI == "/mayachain/version":
				fixture("/endpoints/version/version.json")

			case strings.HasPrefix(req.RequestURI, "/mayachain/node/"):
				fixture("/endpoints/nodeaccount/template.json")

			case strings.HasPrefix(req.RequestURI, "/auth/accounts/"):
				response, _ := json.Marshal(jsonmap{
					"jsonrpc": "2.0",
					"id":      "",
					"result": jsonmap{
						"height": 0,
						"result": jsonmap{
							"value": jsonmap{
								"account_number": "0",
								"sequence":       "0",
							},
						},
					},
				})
				_, err := rw.Write(response)
				c.Assert(err, IsNil)

			case strings.HasPrefix(req.RequestURI, mayaclient.AsgardVault):
				fixture("/endpoints/vaults/asgard.json")

			case strings.HasPrefix(req.RequestURI, "/mayachain/vaults") &&
				strings.HasSuffix(req.RequestURI, "/signers"):
				fixture("/endpoints/tss/keysign_party.json")

			default:
				c.Fatalf("No Thorchain response for uri '%s' has been mocked.", req.RequestURI)
			}
		}

		if req.RequestURI == "/" {
			mockDashNodeResponse()
		} else {
			mockThorchainResponse()
		}
	}
}
