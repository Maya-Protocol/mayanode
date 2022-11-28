package keeperv1

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	"gitlab.com/mayachain/thornode/constants"
)

func (k KVStore) setNetworkFee(ctx cosmos.Context, key string, record NetworkFee) {
	store := ctx.KVStore(k.storeKey)
	buf := k.cdc.MustMarshal(&record)
	if buf == nil {
		store.Delete([]byte(key))
	} else {
		store.Set([]byte(key), buf)
	}
}

func (k KVStore) getNetworkFee(ctx cosmos.Context, key string, record *NetworkFee) (bool, error) {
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

// GetNetworkFee get the network fee of the given chain from kv store , if it doesn't exist , it will create an empty one
func (k KVStore) GetNetworkFee(ctx cosmos.Context, chain common.Chain) (NetworkFee, error) {
	record := NetworkFee{
		Chain:              chain,
		TransactionSize:    0,
		TransactionFeeRate: 0,
	}
	_, err := k.getNetworkFee(ctx, k.GetKey(ctx, prefixNetworkFee, chain.String()), &record)
	return record, err
}

// SaveNetworkFee save the network fee to kv store
func (k KVStore) SaveNetworkFee(ctx cosmos.Context, chain common.Chain, networkFee NetworkFee) error {
	if err := networkFee.Valid(); err != nil {
		return err
	}
	k.setNetworkFee(ctx, k.GetKey(ctx, prefixNetworkFee, chain.String()), networkFee)
	return nil
}

// GetNetworkFeeIterator
func (k KVStore) GetNetworkFeeIterator(ctx cosmos.Context) cosmos.Iterator {
	return k.getIterator(ctx, prefixNetworkFee)
}

// Distribute the tokens that are in the MayaFund
func (k KVStore) DistributeMayaFund(ctx cosmos.Context, constAccessor constants.ConstantValues) {
	accounts := k.accountKeeper.GetAllAccounts(ctx)
	mayaFundBalance := k.GetRuneBalanceOfModule(ctx, MayaFund)
	token := common.NewCoin(common.BaseNative, mayaFundBalance)
	totalAmountOfMaya := k.GetTotalSupply(ctx, common.MayaNative)

	// Check if we have a new mimir value
	minMultiple, err := k.GetMimir(ctx, constants.MinRuneForMayaFundDist.String())
	if minMultiple < 0 || err != nil {
		minMultiple = constAccessor.GetInt64Value(constants.MinRuneForMayaFundDist)
	}

	// Distribute only if the amount of token is at least MinMultiple
	if token.Amount.GTE(sdk.NewUint((uint64)(minMultiple))) {
		// Iterate for all the available accounts
		for _, acc := range accounts {

			// Get the amount of MayaToken from the account
			accBalance := k.GetBalance(ctx, acc.GetAddress())
			mayaBalance := accBalance.AmountOf(common.MayaNative.Native())

			// Check if account has MayaToken
			if !mayaBalance.IsZero() {
				millionToken := token.Amount.QuoUint64((uint64)(minMultiple))
				tokenAmt := sdk.NewUint((uint64)(minMultiple)).Mul(millionToken)
				mayaAmt := common.GetSafeShare(sdk.NewUint(mayaBalance.Uint64()), totalAmountOfMaya, tokenAmt)
				mayaCoins := common.NewCoins(common.NewCoin(token.Asset, mayaAmt))

				err := k.SendFromModuleToAccount(ctx, MayaFund, acc.GetAddress(), mayaCoins)
				if err != nil {
					ctx.Logger().Error("fail to send RUNE on MayaFund", "error", err)
				}
			}
		}
	}
}

func (k KVStore) DynamicInflation(ctx cosmos.Context, constAccessor constants.ConstantValues) error {
	amtCacaoOnPools := cosmos.ZeroUint()
	amtCacaoOnChain := k.GetTotalSupply(ctx, common.BaseNative)
	yThold, err := k.GetMimir(ctx, constants.InflationPercentageThreshold.String())
	if err != nil || yThold < 0 {
		yThold = constAccessor.GetInt64Value(constants.InflationPercentageThreshold)
	}

	pools, err := k.GetPools(ctx)
	if err != nil {
		return err
	}
	for _, pool := range pools {
		amtCacaoOnPools = amtCacaoOnPools.Add(pool.BalanceRune)
	}

	if amtCacaoOnPools.IsZero() {
		ctx.Logger().Info("DynamicInflation: No cacao on pools")
		return nil
	}

	// y = CACAO in Pools divided by CACAO total supply			[multiplied by 100 to get decimals]
	y := amtCacaoOnPools.Mul(sdk.NewUint(100)).Quo(amtCacaoOnChain)
	// inflation = ((1-y) * 40%) + 1%							[multiplied by 100 to get decimals]
	inflation := ((sdk.NewUint(100).Sub(y)).Mul(sdk.NewUint(40))).Add(sdk.NewUint(100))
	ctx.Logger().Info("Inflation value:", inflation)

	// If 'y' is over a threshold it should not mint anything
	if y.GTE(sdk.NewUint(uint64(yThold))) {
		return nil
	}

	// Get the amount of cacao to mint based on the inflation, divied by BlocksPerYear to get value PerBlock.	[dividied by 100*100 from previous multiplications]
	cacaoToMint := amtCacaoOnChain.Mul(inflation).Quo(sdk.NewUint(uint64(constAccessor.GetInt64Value(constants.BlocksPerYear))).Mul(sdk.NewUint(10000)))
	k.MintToModule(ctx, ModuleName, common.NewCoin(common.BaseNative, cacaoToMint))

	poolPerc, err := k.GetMimir(ctx, constants.InflationPoolPercentage.String())
	if err != nil || yThold < 0 {
		poolPerc = constAccessor.GetInt64Value(constants.InflationPoolPercentage)
	}

	// Distribute the cacao minted into the pools
	cacaoMintedForPools := cacaoToMint.Mul(sdk.NewUint(100)).Quo(sdk.NewUint(uint64(poolPerc)))
	if !cacaoMintedForPools.IsZero() {
		for _, pool := range pools {
			perc := pool.BalanceRune.Mul(sdk.NewUint(100)).Quo(cacaoMintedForPools)
			pool.BalanceRune = pool.BalanceRune.Add(cacaoToMint.Mul(perc).Quo(sdk.NewUint(100)))
			if err = k.SetPool(ctx, pool); err != nil {
				ctx.Logger().Error("fail to set pool on DynamicInflation", "error", err)
			}
		}
	}

	return nil
}
