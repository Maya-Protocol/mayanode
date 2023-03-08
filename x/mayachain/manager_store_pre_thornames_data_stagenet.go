//go:build stagenet
// +build stagenet

package mayachain

import _ "embed"

//go:embed preregister_thornames_stagenet.json
var preregisterTHORNames []byte
