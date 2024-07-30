package mayachain

import (
	"strconv"

	"github.com/blang/semver"

	"gitlab.com/mayachain/mayanode/common"
	cosmos "gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/x/mayachain/keeper"
)

// By default tier is set to 3
const DefaultTierValue = 3

type AddLiquidityMemo struct {
	MemoBase
	Address              common.Address
	AffiliateAddress     common.Address
	AffiliateBasisPoints cosmos.Uint
	Tier                 int64
}

func (m AddLiquidityMemo) GetDestination() common.Address { return m.Address }

func NewAddLiquidityMemo(asset common.Asset, addr, affAddr common.Address, affPts cosmos.Uint, tier int64) AddLiquidityMemo {
	return AddLiquidityMemo{
		MemoBase:             MemoBase{TxType: TxAdd, Asset: asset},
		Address:              addr,
		AffiliateAddress:     affAddr,
		AffiliateBasisPoints: affPts,
		Tier:                 tier,
	}
}

func ParseAddLiquidityMemo(ctx cosmos.Context, keeper keeper.Keeper, asset common.Asset, parts []string) (AddLiquidityMemo, error) {
	if keeper == nil {
		return ParseAddLiquidityMemoV1(ctx, keeper, asset, parts)
	}

	version := keeper.GetVersion()

	switch {
	case version.GTE(semver.MustParse("1.110.0")):
		return ParseAddLiquidityMemoV110(ctx, keeper, asset, parts, version)
	default:
		return ParseAddLiquidityMemoV1(ctx, keeper, asset, parts)
	}
}

func ParseAddLiquidityMemoV110(ctx cosmos.Context, keeper keeper.Keeper, asset common.Asset, parts []string, version semver.Version) (AddLiquidityMemo, error) {
	var err error
	tier := DefaultTierValue
	addr := common.NoAddress
	affAddr := common.NoAddress
	affPts := cosmos.ZeroUint()
	if len(parts) >= 3 && len(parts[2]) > 0 {
		if keeper == nil {
			addr, err = common.NewAddress(parts[2], version)
		} else {
			addr, err = FetchAddress(ctx, keeper, parts[2], asset.Chain)
		}
		if err != nil {
			return AddLiquidityMemo{}, err
		}
	}

	// Check optional parameters
	if len(parts) == 4 && len(parts[3]) > 0 && (parts[3] == "TIER1" || parts[3] == "TIER2") {
		tier, err = strconv.Atoi(parts[3][4:5])
		if err != nil {
			return AddLiquidityMemo{}, err
		}
	} else if len(parts) > 4 && len(parts[3]) > 0 && len(parts[4]) > 0 {
		if keeper == nil {
			affAddr, err = common.NewAddress(parts[3], version)
		} else {
			affAddr, err = FetchAddress(ctx, keeper, parts[3], common.BASEChain)
		}
		if err != nil {
			return AddLiquidityMemo{}, err
		}
		var pts uint64
		pts, err = strconv.ParseUint(parts[4], 10, 64)
		if err != nil {
			return AddLiquidityMemo{}, err
		}
		affPts = cosmos.NewUint(pts)

		if len(parts) > 5 && len(parts[5]) > 0 && (parts[5] == "TIER1" || parts[5] == "TIER2") {
			tier, err = strconv.Atoi(parts[5][4:5])
			if err != nil {
				return AddLiquidityMemo{}, err
			}
		}
	}

	return NewAddLiquidityMemo(asset, addr, affAddr, affPts, int64(tier)), nil
}
