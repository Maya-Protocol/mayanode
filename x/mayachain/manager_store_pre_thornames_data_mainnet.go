//go:build !testnet && !mocknet && !stagenet
// +build !testnet,!mocknet,!stagenet

package mayachain

import _ "embed"

//go:embed preregister_thornames.json
var preregisterTHORNames []byte
