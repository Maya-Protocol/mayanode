package main

import (
	"flag"
	"fmt"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
)

func main() {
	raw := flag.String("p", "", "thor bech32 pubkey")
	flag.Parse()

	if len(*raw) == 0 {
		panic("no pubkey provided")
	}

	// Read in the configuration file for the sdk
	nw := common.GetCurrentChainNetwork()
	switch nw {
	case common.TestNet:
	case common.MockNet:
		fmt.Println("THORChain testnet:")
		config := cosmos.GetConfig()
		config.SetBech32PrefixForAccount("tthor", "tthorpub")
		config.SetBech32PrefixForValidator("tthorv", "tthorvpub")
		config.SetBech32PrefixForConsensusNode("tthorc", "tthorcpub")
		config.Seal()
	case common.StageNet:
		fmt.Println("THORChain stagenet:")
		config := cosmos.GetConfig()
		config.SetBech32PrefixForAccount("sthor", "sthorpub")
		config.SetBech32PrefixForValidator("sthorv", "sthorvpub")
		config.SetBech32PrefixForConsensusNode("sthorc", "sthorcpub")
		config.Seal()
	case common.MainNet:
		fmt.Println("THORChain mainnet:")
		config := cosmos.GetConfig()
		config.SetBech32PrefixForAccount("thor", "thorpub")
		config.SetBech32PrefixForValidator("thorv", "thorvpub")
		config.SetBech32PrefixForConsensusNode("thorc", "thorcpub")
		config.Seal()
	}

	pk, err := common.NewPubKey(*raw)
	if err != nil {
		panic(err)
	}

	chains := common.Chains{
		common.THORChain,
		common.BNBChain,
		common.BTCChain,
		common.ETHChain,
	}

	for _, chain := range chains {
		addr, err := pk.GetAddress(chain)
		if err != nil {
			panic(err)
		}
		fmt.Printf("%s Address: %s\n", chain.String(), addr)
	}
}
