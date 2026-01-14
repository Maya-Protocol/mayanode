package types

import (
	"encoding/json"
	"fmt"

	"gitlab.com/mayachain/mayanode/common"
)

// ExInfo structure is to hold all the information necessary to report external information to MayaNode
type ExInfo struct {
	ReasonId int64        `json:"reason_id"`
	Height   int64        `json:"height"`
	Chain    common.Chain `json:"chain"`
	Data     string       `json:"data"`
}

func NewExInfo(reasonId int64, height int64, chain common.Chain, data string) ExInfo {
	return ExInfo{
		ReasonId: reasonId,
		Height:   height,
		Chain:    chain,
		Data:     data,
	}
}

const (
	_ = iota
	HaltChainExInfoReasonId
)

var validReasons = map[int64]struct{}{
	HaltChainExInfoReasonId: {},
}

func IsValidExInfoReason(reasonId int64) bool {
	_, exists := validReasons[reasonId]
	return exists
}

type ExInfoHaltChain struct {
	Halt bool `json:"halt"`
}

func (e ExInfo) String() string {
	return GetExInfoString(e.ReasonId, e.Height, e.Chain, e.Data)
}

func GetExInfoString(reasonId, height int64, chain common.Chain, data string) string {
	part1 := fmt.Sprintf("ReasonId: %d, Height: %d, Chain: %s", reasonId, height, chain)
	var part2 string
	switch reasonId {
	case HaltChainExInfoReasonId:
		exInfoHaltChain := ExInfoHaltChain{}
		if err := json.Unmarshal([]byte(data), &exInfoHaltChain); err == nil {
			part2 = fmt.Sprintf(" | Halt: %t", exInfoHaltChain.Halt)
		}
	default:
		part2 = " | invalid data"
	}
	return part1 + part2
}
