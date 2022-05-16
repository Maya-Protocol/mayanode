package types

import (
<<<<<<< HEAD
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
=======
	"gitlab.com/thorchain/thornode/common"
	"gitlab.com/thorchain/thornode/common/cosmos"
>>>>>>> a82532040 (WIP Add base slasher)
)

var _ cosmos.Msg = &MsgForgiveSlash{}

// NewMsgForgiveSlash is a constructor function for NewMsgForgiveSlash.
func NewMsgForgiveSlash(asset common.Asset, amount cosmos.Uint, addr, signer cosmos.AccAddress) *MsgForgiveSlash {
	return &MsgForgiveSlash{
		Asset:       asset,
		AssetAmount: amount,
		NodeAddress: addr,
		Signer:      signer,
	}
}

// Route should return the name of the module
func (m *MsgForgiveSlash) Route() string { return RouterKey }

// Type should return the action
func (m MsgForgiveSlash) Type() string { return "forgive_slash" }

// ValidateBasic runs stateless checks on the message
func (m *MsgForgiveSlash) ValidateBasic() error {
	if m.Signer.Empty() {
		return cosmos.ErrInvalidAddress(m.Signer.String())
	}
	if m.Asset.IsEmpty() {
		return cosmos.ErrInvalidAddress(m.Asset.String())
	}
	return nil
}

// GetSignBytes encodes the message for signing
func (m *MsgForgiveSlash) GetSignBytes() []byte {
	return cosmos.MustSortJSON(ModuleCdc.MustMarshalJSON(m))
}

// GetSigners return all the signer who signed this message
func (m *MsgForgiveSlash) GetSigners() []cosmos.AccAddress {
	return []cosmos.AccAddress{m.Signer}
}
