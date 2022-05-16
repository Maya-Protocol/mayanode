package thorchain

import (
	"fmt"

<<<<<<< HEAD
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
=======
	"gitlab.com/thorchain/thornode/common"
	"gitlab.com/thorchain/thornode/common/cosmos"
>>>>>>> a82532040 (WIP Add base slasher)
)

type ForgiveSlashMemo struct {
	MemoBase
	Amount         cosmos.Uint
	ForgiveAsset   common.Asset
	ForgiveAddress cosmos.AccAddress
}

func NewForgiveSlashMemo(asset common.Asset, amt cosmos.Uint, addr cosmos.AccAddress) ForgiveSlashMemo {
	return ForgiveSlashMemo{
		MemoBase:       MemoBase{TxType: TxForgiveSlash},
		Amount:         amt,
		ForgiveAsset:   asset,
		ForgiveAddress: addr,
	}
}

func ParseForgiveSlashMemo(asset common.Asset, parts []string) (ForgiveSlashMemo, error) {
	var err error
	if len(parts) < 4 {
		return ForgiveSlashMemo{}, fmt.Errorf("not enough parameters")
	}
	amount, err := cosmos.ParseUint(parts[2])
	if err != nil {
		return ForgiveSlashMemo{}, fmt.Errorf("forgive amount: %s is invalid", parts[2])
	}

	// DESTADDR can be empty, if it is empty it will forgive all nodes.
	destination := cosmos.AccAddress{}
	if len(parts) > 3 {
		destination, err = cosmos.AccAddressFromBech32(parts[3])
		if err != nil {
			return ForgiveSlashMemo{}, err
		}
	}
	return NewForgiveSlashMemo(asset, amount, destination), nil
}
