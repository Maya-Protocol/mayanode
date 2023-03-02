//go:build stagenet
// +build stagenet

package thorchain

import _ "embed"

//go:embed preregister_thornames_stagenet.json
var preregisterTHORNames []byte
