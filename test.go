package main

import (
	"fmt"
	bech32 "github.com/btcsuite/btcutil/bech32"
	// common "gitlab.com/mayachain/thornode/common"
)

func main() {
	// add := "terravaloper1fx6pfcffz3h2559tm46gjpj8nvmtqchj6pq222"
	add := "terravaloper1fx6pfcffz3h2559tm46gjpj8nvmtqchj0qe7tr"
	_, _, err := bech32.Decode(string(add))
	//aztecAdd, err := common.NewAddress(add)
	fmt.Println(err)
	// fmt.Println(aztecAdd)
}
