package mayachain

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/armon/go-metrics"
	"github.com/cosmos/cosmos-sdk/telemetry"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

// ExInfoHandler is to handle ExInfo message
type ExInfoHandler struct {
	mgr Manager
}

// NewExInfoHandler create new instance of ExInfoHandler
func NewExInfoHandler(mgr Manager) ExInfoHandler {
	return ExInfoHandler{
		mgr: mgr,
	}
}

func (h ExInfoHandler) validateInnerMsg(ctx cosmos.Context, msg MsgExInfo) error {
	switch msg.ReasonId {
	case types.HaltChainExInfoReasonId:
		return nil
	default:
		return fmt.Errorf("unknown reason id %d", msg.ReasonId)
	}
}

func (h ExInfoHandler) handleInnerMsg(ctx cosmos.Context, msg MsgExInfo) (*cosmos.Result, error) {
	switch msg.ReasonId {
	case types.HaltChainExInfoReasonId:
		return h.handleHaltChainExInfo(ctx, msg)
	default:
		return nil, fmt.Errorf("unknown reason id %d", msg.ReasonId)
	}
}

func (h ExInfoHandler) handleConsensus(ctx cosmos.Context, msg MsgExInfo) (bool, error) {
	switch msg.ReasonId {
	case types.HaltChainExInfoReasonId:
		return h.handleHaltChainConsensus(ctx, msg)
	default:
		return false, fmt.Errorf("unknown reason id %d", msg.ReasonId)
	}
}

// Run is the main entry point to execute ExInfo logic
func (h ExInfoHandler) Run(ctx cosmos.Context, m cosmos.Msg) (*cosmos.Result, error) {
	msg, ok := m.(*MsgExInfo)
	if !ok {
		return nil, errInvalidMessage
	}
	if err := h.validate(ctx, *msg); err != nil {
		ctx.Logger().Error("msg exinfo failed validation", "error", err)
		return nil, err
	}
	return h.handle(ctx, *msg)
}

func (h ExInfoHandler) validate(ctx cosmos.Context, msg MsgExInfo) error {
	return h.validateV1(ctx, msg)
}

func (h ExInfoHandler) validateV1(ctx cosmos.Context, msg MsgExInfo) error {
	if err := msg.ValidateBasic(); err != nil {
		return err
	}
	if !types.IsValidExInfoReason(msg.ReasonId) {
		return cosmos.ErrUnknownRequest(fmt.Sprintf("invalid ReasonId %d in MsgExInfo", msg.ReasonId))
	}
	if err := msg.Chain.Validate(); err != nil {
		return cosmos.ErrUnknownRequest(fmt.Sprintf("invalid HaltExInfo chain: %s", err))
	}
	ex := ExInfo{
		ReasonId: msg.ReasonId,
		Height:   msg.Height,
		Chain:    msg.Chain,
		Data:     msg.Data,
	}
	m, err := NewMsgExInfo(ex, msg.Signer)
	if err != nil {
		ctx.Logger().Error("fail to reconstruct msg exinfo", "error", err)
		return err
	}
	if !m.Id.Equals(msg.Id) {
		return cosmos.ErrUnknownRequest("invalid exinfo message")
	}
	if !isSignedByActiveNodeAccounts(ctx, h.mgr.Keeper(), msg.GetSigners()) {
		return cosmos.ErrUnauthorized(errNotAuthorized.Error())
	}

	return h.validateInnerMsg(ctx, msg)
}

func (h ExInfoHandler) handle(ctx cosmos.Context, msg MsgExInfo) (*cosmos.Result, error) {
	ctx.Logger().Info("handleMsgExInfo request received", "exinfo", msg.GetString())
	return h.handleV1(ctx, msg)
}

func (h ExInfoHandler) handleHaltChainConsensus(ctx cosmos.Context, msg MsgExInfo) (bool, error) {
	voter, err := h.mgr.Keeper().GetHaltChainExInfoVoter(ctx, msg.Id, msg.ReasonId, msg.Chain)
	if err != nil {
		return false, fmt.Errorf("fail to get exinfo voter, err: %w", err)
	}

	observeSlashPoints := h.mgr.GetConstants().GetInt64Value(constants.ObserveSlashPoints)
	observeFlex := h.mgr.GetConstants().GetInt64Value(constants.ObservationDelayFlexibility)

	slashCtx := ctx.WithContext(context.WithValue(ctx.Context(), constants.CtxMetricLabels, []metrics.Label{
		telemetry.NewLabel("reason", "failed_observe_exinfo"),
	}))
	h.mgr.Slasher().IncSlashPoints(slashCtx, observeSlashPoints, msg.Signer)

	if voter.Empty() {
		voter = NewHaltChainExInfoVoter(msg.Id, msg.ReasonId, msg.Height, msg.Chain, msg.Data)
	}
	if !voter.Sign(msg.Signer) {
		ctx.Logger().Info("signer already signed MsgExInfo", "signer", msg.Signer.String(), "Height", msg.Height, "InfoId", msg.ReasonId, "Data", msg.Data)
		return false, nil
	}
	h.mgr.Keeper().SetHaltChainExInfoVoter(ctx, voter)
	active, err := h.mgr.Keeper().ListActiveValidators(ctx)
	if err != nil {
		return false, wrapError(ctx, err, "fail to get list of active node accounts")
	}
	if !voter.HasConsensus(active) {
		return false, nil
	}
	// from this point , exinfo reach consensus
	if voter.ConsensusBlockHeight > 0 {
		if (voter.ConsensusBlockHeight + observeFlex) >= ctx.BlockHeight() {
			h.mgr.Slasher().DecSlashPoints(slashCtx, observeSlashPoints, msg.Signer)
		}
		// exinfo tx already processed
		return false, nil
	}
	voter.ConsensusBlockHeight = ctx.BlockHeight()
	h.mgr.Keeper().SetHaltChainExInfoVoter(ctx, voter)
	// decrease the slash points
	h.mgr.Slasher().DecSlashPoints(slashCtx, observeSlashPoints, voter.GetSigners()...)

	return true, nil
}

func (h ExInfoHandler) handleV1(ctx cosmos.Context, msg MsgExInfo) (*cosmos.Result, error) {
	hasConsensus, err := h.handleConsensus(ctx, msg)
	if err != nil || !hasConsensus {
		return &cosmos.Result{}, err
	}

	var res *cosmos.Result
	res, err = h.handleInnerMsg(ctx, msg)
	if err != nil {
		err = fmt.Errorf("fail to handle inner ExInfo message: %w", err)
		ctx.Logger().Error(err.Error())
		return res, err
	}

	return &cosmos.Result{}, nil
}

// handle the thorchain halt exinfo message
func (h ExInfoHandler) handleHaltChainExInfo(ctx cosmos.Context, msg MsgExInfo) (*cosmos.Result, error) {
	var err error
	haltChainExInfo := ExInfoHaltChain{}
	if err = json.Unmarshal([]byte(msg.Data), &haltChainExInfo); err != nil {
		return &cosmos.Result{}, fmt.Errorf("fail to unmarshal ExInfoHaltChain data: %w", err)
	}
	var mimirHaltKey string
	if msg.Chain.Equals(common.THORChain) {
		mimirHaltKey = "HaltTHORTrading"
	} else {
		mimirHaltKey = fmt.Sprintf("Halt%sChainAgg", msg.Chain)
	}
	var mimirHalt int64
	mimirHalt, err = h.mgr.Keeper().GetMimir(ctx, mimirHaltKey)
	if err != nil {
		ctx.Logger().Error("fail to get mimir", "mimir", mimirHaltKey, "error", err)
	}
	if mimirHalt == 1 || (mimirHalt > 1) == haltChainExInfo.Halt {
		// THORTrading/Halt%sChainAgg halted manually or halt already set to desired state
		return &cosmos.Result{}, nil
	}
	newMimirValue := int64(0)
	if haltChainExInfo.Halt {
		newMimirValue = ctx.BlockHeight()
	}
	h.mgr.Keeper().SetMimir(ctx, mimirHaltKey, newMimirValue)
	mimirEvent := NewEventSetMimir(strings.ToUpper(mimirHaltKey), strconv.FormatInt(newMimirValue, 10))
	if err := h.mgr.EventMgr().EmitEvent(ctx, mimirEvent); err != nil {
		ctx.Logger().Error("fail to emit set_mimir event", "error", err)
	}
	ctx.Logger().Info("Mimir value set upon thornode mimir change (HaltTrading, HaltChainGlobal, HaltTrading, HaltTHORChain, Halt<chain>Chain, Halt<Chain>Trading, SolvencyHalt<chain>Chain, Halt<chain>Trading)", "mimir", mimirHaltKey, "set to", newMimirValue)
	return &cosmos.Result{}, nil
}
