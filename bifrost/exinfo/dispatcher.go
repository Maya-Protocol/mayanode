package exinfo

import (
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/cenkalti/backoff"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	btypes "gitlab.com/mayachain/mayanode/bifrost/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

// reporter map for each chain
func createReporters(client ChainClient, mayachainBridge MayachainBridge) Reporters {
	reporters := Reporters{}
	// add other exinfo reporters
	switch client.GetChain() {
	case common.THORChain:
		// THORChain reports halt chain
		return append(reporters, newHaltChainReporter(client, mayachainBridge))
	default:
		return reporters
	}
}

type dispatcher struct {
	logger          zerolog.Logger
	exInfoQueue     chan ExInfoBatch
	stopper         chan struct{}
	wg              *sync.WaitGroup
	chains          map[common.Chain]ChainClient
	mayachainBridge mayaclient.MayachainBridge
	errCounter      *prometheus.CounterVec
	reporters       map[common.Chain]Reporters
	chainLocksMu    sync.RWMutex
	chainLocks      map[common.Chain]*sync.Mutex
}

// NewDispatcher creates a new ExInfo dispatcher instance for the provided chains
func NewDispatcher(chains map[common.Chain]ChainClient, mayachainBridge MayachainBridge, errCounter *prometheus.CounterVec, stopper chan struct{}, wg *sync.WaitGroup) btypes.ExInfoDispatcher {
	logger := log.Logger.With().Str("module", "exinfo_reporter").Logger()
	exInfoQueue := make(chan ExInfoBatch)
	reporters := make(map[common.Chain]Reporters, len(chains))
	chainLocks := make(map[common.Chain]*sync.Mutex, len(chains))
	for _, client := range chains {
		chain := client.GetChain()
		reporters[chain] = createReporters(client, mayachainBridge)
		chainLocks[chain] = &sync.Mutex{}
	}

	d := &dispatcher{
		logger:          logger,
		stopper:         stopper,
		wg:              wg,
		chains:          chains,
		mayachainBridge: mayachainBridge,
		errCounter:      errCounter,
		exInfoQueue:     exInfoQueue,
		reporters:       reporters,
		chainLocks:      chainLocks,
	}

	d.start()

	return d
}

func (d *dispatcher) start() {
	d.wg.Add(2)
	go d.runner(
		// get chain-specific timing
		func(chain common.Chain) time.Duration {
			// You can define chain-specific check intervals here
			return constants.MayachainBlockTime
		},
	)
	go d.processExInfoQueue()
}

func (d *dispatcher) processExInfoQueue() {
	d.logger.Info().Msg("exinfo dispatcher (processExInfoQueue) started")
	defer func() {
		d.wg.Done()
		d.logger.Info().Msg("exinfo dispatcher (processExInfoQueue) stopped")
	}()

	for {
		select {
		case <-d.stopper:
			return
		case exInfoBatch, more := <-d.exInfoQueue:
			if !more {
				return
			}
			// send all exinfo reports to mayachain
			if err := d.sendCollectedToMayachain(exInfoBatch); err != nil {
				d.logger.Err(err).Msg("fail to send exinfo to mayachain")
			}
		}
	}
}

func (d *dispatcher) Process(chain common.Chain, height int64) {
	d.wg.Add(1)
	go d.processInternal(chain, fromBlockScanner, height)
}

func (d *dispatcher) processInternal(chain common.Chain, from triggeredFrom, height int64) {
	defer d.wg.Done()

	logger := d.logger.With().Stringer("chain", chain).Stringer("from", from).Int64("height", height).Logger()

	lock := d.getChainLock(chain)
	lock.Lock()
	defer lock.Unlock()

	var err error
	var allExInfo, reportedExInfo ExInfoBatch
	reporters, ok := d.reporters[chain]
	if !ok {
		logger.Error().Msg("internal error: reporters not found for chain")
		return
	}
	for _, reporter := range reporters {
		if !reporter.ShouldReport(from, height) {
			continue
		}
		// collect all exinfo reports
		reportedExInfo, err = reporter.Collect(from)
		if err != nil {
			logger.Err(err).Stringer("reporter", reporter).Msg("fail to collect reports")
			continue
		}
		allExInfo = append(allExInfo, reportedExInfo...)
	}
	if len(allExInfo) > 0 {
		select {
		case d.exInfoQueue <- allExInfo:
			// Successfully sent the batch
		case <-d.stopper:
			logger.Debug().Msg("dispatcher stopped, dropping exinfo batch")
			return
		case <-time.After(constants.MayachainBlockTime):
			logger.Error().Msg("fail to send exinfo batch to queue: timeout")
		}
	}
}

func (d *dispatcher) sendCollectedToMayachain(allExInfo ExInfoBatch) error {
	nodeStatus, err := d.mayachainBridge.FetchNodeStatus()
	if err != nil {
		return fmt.Errorf("failed to get node status: %w", err)
	}

	if nodeStatus != types.NodeStatus_Active {
		return nil
	}

	for _, exInfo := range allExInfo {
		if !types.IsValidExInfoReason(exInfo.ReasonId) {
			d.logger.Error().Int64("reasonId", exInfo.ReasonId).Msg("invalid ExInfo reasonId")
			continue
		}
		if err := d.sendExInfoToMayachain(exInfo); err != nil {
			if d.errCounter != nil {
				d.errCounter.WithLabelValues("fail_to_broadcast_exinfo", "").Inc()
			}
			d.logger.Error().Err(err).Msg("fail to broadcast exinfo tx")
		}
		d.logger.Info().Stringer("exinfo", exInfo).Msg("exinfo (MsgExInfo) sent to mayachain")
	}
	return nil
}

func (d *dispatcher) sendExInfoToMayachain(exInfo ExInfo) error {
	msg := d.mayachainBridge.GetExInfoMsg(exInfo)
	if msg == nil {
		return fmt.Errorf("fail to create exinfo message")
	}
	err := msg.ValidateBasic()
	if err != nil {
		return err
	}
	bf := backoff.NewExponentialBackOff()
	bf.MaxElapsedTime = constants.MayachainBlockTime
	return backoff.Retry(func() error {
		txID, err := d.mayachainBridge.Broadcast(msg)
		if err != nil {
			strHeight := strconv.FormatInt(exInfo.Height, 10)
			if d.errCounter != nil {
				d.errCounter.WithLabelValues("fail_to_send_to_mayachain", strHeight).Inc()
			}
			return fmt.Errorf("fail to send the MsgExInfo to mayachain: %w", err)
		}
		d.logger.Info().Int64("block", exInfo.Height).Stringer("mayachain hash", txID).Stringer("ExInfo", exInfo).Msg("sign and send MsgExInfo to mayachain successfully")
		return nil
	}, bf)
}

func (d *dispatcher) getChainLock(chain common.Chain) *sync.Mutex {
	// Check if lock already present
	d.chainLocksMu.RLock()
	lock, ok := d.chainLocks[chain]
	d.chainLocksMu.RUnlock()
	if ok {
		return lock
	}

	// Lock not present so upgrade to write lock to create one
	d.chainLocksMu.Lock()
	defer d.chainLocksMu.Unlock()
	// Another goroutine might have created the lock
	if lock, ok = d.chainLocks[chain]; ok {
		return lock
	}

	// No lock yet, create and store a new one for this chain
	lock = &sync.Mutex{}
	d.chainLocks[chain] = lock
	return lock
}
