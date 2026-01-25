package keeperv1

import (
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
)

// GetOutboundFeeWithheldCacao - record of CACAO collected by the Reserve for an Asset's outbound fees
func (k KVStore) GetOutboundFeeWithheldCacao(ctx cosmos.Context, outAsset common.Asset) (cosmos.Uint, error) {
	var record uint64
	_, err := k.getUint64(ctx, k.GetKey(ctx, prefixOutboundFeeWithheldCacao, outAsset.String()), &record)
	return cosmos.NewUint(record), err
}

// AddToOutboundFeeWithheldCacao - add to record of CACAO collected by the Reserve for an Asset's outbound fees
func (k KVStore) AddToOutboundFeeWithheldCacao(ctx cosmos.Context, outAsset common.Asset, withheld cosmos.Uint) error {
	outboundFeeWithheldCacao, err := k.GetOutboundFeeWithheldCacao(ctx, outAsset)
	if err != nil {
		return err
	}

	outboundFeeWithheldCacao = outboundFeeWithheldCacao.Add(withheld)
	k.setUint64(ctx, k.GetKey(ctx, prefixOutboundFeeWithheldCacao, outAsset.String()), outboundFeeWithheldCacao.Uint64())
	return nil
}

// GetOutboundFeeWithheldCacaoIterator to iterate through all Assets' OutboundFeeWithheldCacao
// (e.g. for hard-fork GenesisState export)
func (k KVStore) GetOutboundFeeWithheldCacaoIterator(ctx cosmos.Context) cosmos.Iterator {
	return k.getIterator(ctx, prefixOutboundFeeWithheldCacao)
}

// GetOutboundFeeSpentCacao - record of CACAO spent by the Reserve for an Asset's outbounds' gas costs
func (k KVStore) GetOutboundFeeSpentCacao(ctx cosmos.Context, outAsset common.Asset) (cosmos.Uint, error) {
	var record uint64
	_, err := k.getUint64(ctx, k.GetKey(ctx, prefixOutboundFeeSpentCacao, outAsset.String()), &record)
	return cosmos.NewUint(record), err
}

// AddToOutboundFeeSpentCacao - add to record of CACAO spent by the Reserve for an Asset's outbounds' gas costs
func (k KVStore) AddToOutboundFeeSpentCacao(ctx cosmos.Context, outAsset common.Asset, spent cosmos.Uint) error {
	outboundFeeSpentCacao, err := k.GetOutboundFeeSpentCacao(ctx, outAsset)
	if err != nil {
		return err
	}

	outboundFeeSpentCacao = outboundFeeSpentCacao.Add(spent)
	k.setUint64(ctx, k.GetKey(ctx, prefixOutboundFeeSpentCacao, outAsset.String()), outboundFeeSpentCacao.Uint64())
	return nil
}

// GetOutboundFeeSpentCacaoIterator to iterate through all Assets' OutboundFeeSpentCacao
// (e.g. for hard-fork GenesisState export)
func (k KVStore) GetOutboundFeeSpentCacaoIterator(ctx cosmos.Context) cosmos.Iterator {
	return k.getIterator(ctx, prefixOutboundFeeSpentCacao)
}
