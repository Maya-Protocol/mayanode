package thorchain

import (
	"strings"
)

type CosmosAssetMapping struct {
	CosmosDenom     string
	CosmosDecimals  int
	BASEChainSymbol string
}

// CosmosAssetMappings maps a Cosmos denom to a BASEChain symbol and provides the asset decimals
var CosmosAssetMappings = []CosmosAssetMapping{
	{
		CosmosDenom:     "cacao",
		CosmosDecimals:  8,
		BASEChainSymbol: "CACAO",
	},
}

func GetAssetByCosmosDenom(denom string) (CosmosAssetMapping, bool) {
	for _, asset := range CosmosAssetMappings {
		if strings.EqualFold(asset.CosmosDenom, denom) {
			return asset, true
		}
	}
	return CosmosAssetMapping{}, false
}

func GetAssetByThorchainSymbol(symbol string) (CosmosAssetMapping, bool) {
	for _, asset := range CosmosAssetMappings {
		if strings.EqualFold(asset.BASEChainSymbol, symbol) {
			return asset, true
		}
	}
	return CosmosAssetMapping{}, false
}
