package keeperv1

import (
	"fmt"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/x/thorchain/keeper/types"
)

const LATier_Dont_Exist = int64(123456789)

func (k KVStore) setLiquidityProvider(ctx cosmos.Context, key string, record LiquidityProvider) {
	store := ctx.KVStore(k.storeKey)
	buf := k.cdc.MustMarshal(&record)
	if buf == nil {
		store.Delete([]byte(key))
	} else {
		store.Set([]byte(key), buf)
	}
}

func (k KVStore) getLiquidityProvider(ctx cosmos.Context, key string, record *LiquidityProvider) (bool, error) {
	store := ctx.KVStore(k.storeKey)
	if !store.Has([]byte(key)) {
		return false, nil
	}

	bz := store.Get([]byte(key))
	if err := k.cdc.Unmarshal(bz, record); err != nil {
		return true, dbError(ctx, fmt.Sprintf("Unmarshal kvstore: (%T) %s", record, key), err)
	}
	return true, nil
}

func (k KVStore) setLiquidityAuctionTier(ctx cosmos.Context, key string, record LiquidityAuctionTier) {
	store := ctx.KVStore(k.storeKey)
	buf := k.cdc.MustMarshal(&record)
	if buf == nil {
		store.Delete([]byte(key))
	} else {
		store.Set([]byte(key), buf)
	}
}

func (k KVStore) getLiquidityAuctionTier(ctx cosmos.Context, key string, record *LiquidityAuctionTier) (bool, error) {
	store := ctx.KVStore(k.storeKey)
	if !store.Has([]byte(key)) {
		return false, nil
	}

	bz := store.Get([]byte(key))
	if err := k.cdc.Unmarshal(bz, record); err != nil {
		return true, dbError(ctx, fmt.Sprintf("Unmarshal kvstore: (%T) %s", record, key), err)
	}
	return true, nil
}

// GetLiquidityProviderIterator iterate liquidity providers
func (k KVStore) GetLiquidityProviderIterator(ctx cosmos.Context, asset common.Asset) cosmos.Iterator {
	key := k.GetKey(ctx, prefixLiquidityProvider, (&LiquidityProvider{Asset: asset}).Key())
	return k.getIterator(ctx, types.DbPrefix(key))
}

func (k KVStore) GetTotalSupply(ctx cosmos.Context, asset common.Asset) cosmos.Uint {
	if k.GetVersion().GTE(semver.MustParse("1.91.0")) {
		// when pool ragnarok started , synth unit become zero
		lay1Asset := asset.GetLayer1Asset()
		ragStart, _ := k.GetPoolRagnarokStart(ctx, lay1Asset)
		if ragStart > 0 {
			return cosmos.ZeroUint()
		}
	}
	coin := k.coinKeeper.GetSupply(ctx, asset.Native())
	return cosmos.NewUint(coin.Amount.Uint64())
}

// GetLiquidityProvider retrieve liquidity provider from the data store
func (k KVStore) GetLiquidityProvider(ctx cosmos.Context, asset common.Asset, addr common.Address) (LiquidityProvider, error) {
	record := LiquidityProvider{
		Asset:             asset,
		RuneAddress:       addr,
		Units:             cosmos.ZeroUint(),
		PendingRune:       cosmos.ZeroUint(),
		PendingAsset:      cosmos.ZeroUint(),
		RuneDepositValue:  cosmos.ZeroUint(),
		AssetDepositValue: cosmos.ZeroUint(),
		NodeBondAddress:   nil,
	}
	if !addr.IsChain(common.BaseAsset().Chain) {
		record.AssetAddress = addr
		record.RuneAddress = common.NoAddress
	}

	_, err := k.getLiquidityProvider(ctx, k.GetKey(ctx, prefixLiquidityProvider, record.Key()), &record)
	if err != nil {
		return record, err
	}

	return record, nil
}

// GetLiquidityProviderByAssets returns an LP in the provided assets
func (k KVStore) GetLiquidityProviderByAssets(ctx cosmos.Context, assets common.Assets, addr common.Address) (LiquidityProviders, error) {
	liquidityProviders := LiquidityProviders{}

	for _, asset := range assets {
		lp, err := k.GetLiquidityProvider(ctx, asset, addr)
		if err != nil {
			return liquidityProviders, err
		}
		if lp.Units.GT(cosmos.ZeroUint()) {
			liquidityProviders = append(liquidityProviders, lp)
		}
	}

	return liquidityProviders, nil
}

// CalcLPLiquidityBond returns the liquidity value of the LP in rune
func (k KVStore) CalcLPLiquidityBond(ctx cosmos.Context, addr common.Address) (cosmos.Uint, error) {
	liquidity := cosmos.ZeroUint()
	lps, err := k.GetLiquidityProviderByAssets(ctx, LiquidityPools, addr)
	if err != nil {
		return cosmos.ZeroUint(), err
	}

	for _, lp := range lps {
		pool, err := k.GetPool(ctx, lp.Asset)
		if err != nil {
			return cosmos.ZeroUint(), err
		}

		liquidity = liquidity.Add(common.GetSafeShare(lp.Units, pool.LPUnits, pool.BalanceRune))
		liquidity = liquidity.Add(pool.AssetValueInRune(common.GetSafeShare(lp.Units, pool.LPUnits, pool.BalanceAsset)))
	}
	return liquidity, nil
}

// SetLiquidityProvider save the liquidity provider to kv store
func (k KVStore) SetLiquidityProvider(ctx cosmos.Context, lp LiquidityProvider) {
	k.setLiquidityProvider(ctx, k.GetKey(ctx, prefixLiquidityProvider, lp.Key()), lp)
}

// SetLiquidityProvider save the liquidity provider to kv store
func (k KVStore) SetLiquidityProviders(ctx cosmos.Context, lps LiquidityProviders) {
	for _, liquidityProvider := range lps {
		k.SetLiquidityProvider(ctx, liquidityProvider)
	}
}

// RemoveLiquidityProvider remove the liquidity provider to kv store
func (k KVStore) RemoveLiquidityProvider(ctx cosmos.Context, lp LiquidityProvider) {
	k.del(ctx, k.GetKey(ctx, prefixLiquidityProvider, lp.Key()))
}

// SetLiquidityAuctionTier save the liquidity auction tier to kv store
// if tier already set, it will only be updated if new tier it's equal or greater
func (k KVStore) SetLiquidityAuctionTier(ctx cosmos.Context, addr common.Address, newTier int64) error {
	newLATier := LiquidityAuctionTier{
		Address: addr,
		Tier:    newTier,
	}

	oldTier, err := k.GetLiquidityAuctionTier(ctx, newLATier.Address)
	if err != nil {
		return err
	}
	if oldTier != LATier_Dont_Exist && newLATier.Tier > oldTier {
		return cosmos.ErrUnknownRequest("you could not set a higher tier, only equal or lower")
	}

	k.setLiquidityAuctionTier(ctx, k.GetKey(ctx, prefixLiquidityAuctionTier, newLATier.Key()), newLATier)
	return nil
}

// GetLiquidityAuctionTier retrieve liquidity auction tier from the data store
// if liquidity auction tier doesn't exist, return const LATier_Dont_Exist
func (k KVStore) GetLiquidityAuctionTier(ctx cosmos.Context, addr common.Address) (int64, error) {
	record := LiquidityAuctionTier{
		Address: addr,
	}
	if !addr.IsChain(common.BaseAsset().Chain) {
		record.Address = common.NoAddress
	}

	has, err := k.getLiquidityAuctionTier(ctx, k.GetKey(ctx, prefixLiquidityAuctionTier, record.Key()), &record)
	if err != nil {
		return 0, err
	}
	if !has {
		return LATier_Dont_Exist, nil
	}

	return record.Tier, nil
}
