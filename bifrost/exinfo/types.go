package exinfo

import (
	"fmt"

	"github.com/rs/zerolog"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

// alias
type (
	ChainClient     = chainclients.ChainClient
	MayachainBridge = mayaclient.MayachainBridge
	ExInfo          = types.ExInfo
)

type ExInfoBatch []ExInfo

type triggeredFrom uint8

const (
	_ triggeredFrom = iota
	fromBlockScanner
	fromRunner
)

func (from triggeredFrom) String() string {
	switch from {
	case fromBlockScanner:
		return "block_scanner"
	case fromRunner:
		return "runner"
	default:
		return "unknown"
	}
}

type Reporter interface {
	String() string
	Collect(from triggeredFrom) (collectedExInfo ExInfoBatch, err error)
	ShouldReport(from triggeredFrom, height int64) bool
}

type Reporters []Reporter

type baseReporter struct {
	logger          zerolog.Logger
	client          ChainClient
	mayachainBridge MayachainBridge
}

func (r baseReporter) getRelevantHeight(from triggeredFrom) (int64, error) {
	if from == fromRunner {
		chainHeight, err := r.client.GetHeight()
		if err != nil {
			return -1, fmt.Errorf("fail to get chain height: %w", err)
		}
		return chainHeight, nil
	} else {
		fetchHeight, err := r.client.GetBlockScannerHeight()
		if err != nil {
			return -1, fmt.Errorf("fail to get fetch (blockscanner) height: %w", err)
		}
		return fetchHeight, nil
	}
}
