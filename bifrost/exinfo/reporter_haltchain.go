package exinfo

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/config"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

type haltChainReporter struct {
	baseReporter
	mimirTC              map[string]int64
	allChains            map[common.Chain]struct{}
	knownThorchainChains []common.Chain
}

func newHaltChainReporter(client ChainClient, mayachainBridge MayachainBridge) haltChainReporter {
	logger := log.Logger.With().Str("module", "halt_chain_reporter").Logger()

	chainsFromConfig := config.GetBifrost().ExInfo.HaltChainKnownThorchainChains
	if len(chainsFromConfig) == 0 {
		chainsFromConfig = []string{"THOR"} // THORChain is mandatory
	}

	chainSet := make(map[common.Chain]struct{})
	knownChains := make([]common.Chain, 0, len(chainsFromConfig))
	for _, entry := range chainsFromConfig {
		chainName := strings.ToUpper(strings.TrimSpace(entry))
		if chainName == "" {
			continue
		}
		chain, err := common.NewChain(chainName)
		if err != nil {
			logger.Warn().Err(err).Str("chain", chainName).Msg("skip invalid haltchain entry from config")
			continue
		}
		if _, seen := chainSet[chain]; seen {
			continue
		}
		chainSet[chain] = struct{}{}
		knownChains = append(knownChains, chain)
	}
	return haltChainReporter{
		baseReporter: baseReporter{
			logger:          logger,
			client:          client,
			mayachainBridge: mayachainBridge,
		},
		knownThorchainChains: knownChains,
	}
}

func (r haltChainReporter) String() string {
	return "halt_chain_reporter"
}

func (r haltChainReporter) Collect(from triggeredFrom) (allExInfo ExInfoBatch, err error) {
	if !r.client.GetChain().Equals(common.THORChain) {
		return nil, fmt.Errorf("halt chain reporter client must be thorchain client")
	}
	if r.mimirTC, err = r.fetchTCMimir(); err != nil {
		return nil, fmt.Errorf("fail to fetch THORChain mimir: %w", err)
	}
	// Convert AllChains array to a map for fast lookup
	r.allChains = make(map[common.Chain]struct{})
	for _, chain := range common.AllChains {
		r.allChains[chain] = struct{}{}
	}
	// get the current THORChain block height
	var tcChainHeight int64
	tcChainHeight, err = r.client.GetHeight()
	if err != nil {
		return nil, fmt.Errorf("fail to get chain height: %w", err)
	}
	chainsToCheck := r.getChainsToCheck()
	for _, chain := range chainsToCheck {
		var shouldReport, shouldHalt bool
		if shouldReport, shouldHalt, err = r.checkChainForHalt(chain, tcChainHeight); err != nil {
			r.logger.Err(err).Stringer("chain", chain).Msg("fail to check TC chain for HALTxxx")
			continue
		}
		if shouldReport {
			var exInfo ExInfo
			exInfo, err = r.createExInfo(shouldHalt, chain, from)
			if err != nil {
				r.logger.Err(err).Stringer("chain", chain).Msg("fail to create exinfo")
				continue
			}
			r.logger.Info().Stringer("exinfo", exInfo).Msg("exinfo haltchain report")
			allExInfo = append(allExInfo, exInfo)
		}
	}

	return allExInfo, nil
}

func (r haltChainReporter) ShouldReport(from triggeredFrom, _ int64) bool {
	if from == fromRunner {
		// report from runner only if TC block scanner is halted and it's not admin halt (1)
		haltHeight, err := r.mayachainBridge.GetMimir("HaltTHORChain")
		if err != nil {
			r.logger.Err(err).Msg("fail to get mimir 'HaltTHORChain'")
			return false
		}
		return haltHeight > 1
	}

	return true
}

type THORChainMimirGetter interface {
	GetTHORChainMimir() (map[string]int64, error)
}

func (r *haltChainReporter) fetchTCMimir() (mimirTC map[string]int64, err error) {
	// Try to use the client as a THORChainMimirGetter
	mimirGetter, ok := r.client.(THORChainMimirGetter)
	if !ok {
		return nil, fmt.Errorf("client does not support GetTHORChainMimir")
	}
	mimirTC, err = mimirGetter.GetTHORChainMimir()
	if err != nil {
		return nil, fmt.Errorf("fail to get TC mimir: %w", err)
	}
	return mimirTC, nil
}

func (r *haltChainReporter) getTCMimir(key string) int64 {
	if r.mimirTC != nil {
		if val, found := r.mimirTC[strings.ToUpper(key)]; found {
			return val
		}
	}
	return -1
}

// Here we iterate through all the chains supported by THORChain by finding all "HALTxxxCHAIN" mimir keys on thornode.
// Later, we will exclude the chains supported by Maya, so we will be working with chains exclusive to THORChain.
// The exception - a special case – is THORChain itself, because we want to check for global Halts (eg. HaltChainGlobal etc.).
func (r haltChainReporter) getChainsToCheck() []common.Chain {
	// known chains on THORChain (initial set), it doesn't matter if it's not exact but THOR must be here
	chainsToCheckMap := map[string]struct{}{}
	chainsToCheck := []common.Chain{}
	for _, chain := range r.knownThorchainChains {
		chainsToCheck = append(chainsToCheck, chain)
		chainsToCheckMap[chain.String()] = struct{}{}
	}
	// add other chains that are not included in the list above but have HALTxxxCHAIN mimir on TC
	re := regexp.MustCompile(`^HALT(.+)CHAIN$`)
	for mimirKey := range r.mimirTC {
		// match keys in the form "HALTxxxCHAIN"
		foundChain := re.FindStringSubmatch(mimirKey)
		if foundChain == nil {
			continue
		}
		// create chain from the matched string (xxx)
		chain, err := common.NewChain(foundChain[1])
		if err != nil {
			r.logger.Info().Msgf("fail to create Chain from THORChain mimir key %s (filtered with regexp `^HALT(.+)CHAIN$`", foundChain[1])
			continue
		}
		// skip chains supported by Maya (except tc)
		if _, found := r.allChains[chain]; found {
			continue
		}
		// skip if it's already added
		if _, found := chainsToCheckMap[chain.String()]; found {
			continue
		}
		chainsToCheckMap[chain.String()] = struct{}{}
		chainsToCheck = append(chainsToCheck, chain)
	}
	return chainsToCheck
}

// Observed THORChain mimirs:
//	HaltChainGlobal, HaltTrading, HaltTHORChain:
// 			if mimir > 0 then set maya.HaltTHORChain to maya.height (halt TC on maya)
//  NodePauseChainGlobal:
// 			if mimir >= tc.height then set maya.HaltTHORChain to maya.height (halt TC on maya)
//         	- NOTE: if NodePauseChainGlobal is X, and the THORChain block height is X-1, then the NodePauseChainGlobal halts
//  Halt<chain>Chain, Halt<chain>Trading, SolvencyHalt<chain>Chain:
// 			if mimir > 0 then set maya.HALT<chain>CHAINAGG to maya.height

func (r haltChainReporter) checkChainForHalt(chain common.Chain, tcHeight int64) (shouldReport bool, shouldHalt bool, err error) {
	halt := false
	var mayaMimirChainHalt string
	var tcMimirsToCheck []string
	if chain.Equals(common.THORChain) {
		// first check HaltTHORChain - it set, skip exinfo completely for THORChain
		var isHaltTHORChainOnMaya int64
		isHaltTHORChainOnMaya, err = r.mayachainBridge.GetMimir("HALTTHORCHAIN")
		if err != nil {
			return false, false, fmt.Errorf("fail to get Mimir HALTTHORCHAIN: %w", err)
		}
		if isHaltTHORChainOnMaya > 0 {
			return false, false, nil
		}

		mayaMimirChainHalt = "HALTTHORTRADING" // check HaltTHORTrading mimir on maya for THORChain
		tcMimirsToCheck = []string{"HaltChainGlobal", "HaltTrading", "HaltTHORChain"}
		// if NodePauseChainGlobal is X, and the THORChain block height is X-1, then the NodePauseChainGlobal halts
		halt = r.getTCMimir("NodePauseChainGlobal") > 0 && r.getTCMimir("NodePauseChainGlobal") > tcHeight
	} else {
		mayaMimirChainHalt = fmt.Sprintf("HALT%sCHAINAGG", chain) // check HALT<chain>CHAINAGG mimir on maya for other chains except THORChain
		tcMimirsToCheck = []string{"Halt%sChain", "Halt%sTrading", "SolvencyHalt%sChain"}
		for i, mimirTemplate := range tcMimirsToCheck {
			tcMimirsToCheck[i] = fmt.Sprintf(mimirTemplate, chain)
		}
	}
	isHaltedOnMayaAt, err := r.mayachainBridge.GetMimir(mayaMimirChainHalt)
	if err != nil {
		return false, false, fmt.Errorf("fail to get Mimir %s: %w", mayaMimirChainHalt, err)
	}
	// if HaltTHORTrading / THORChainHalt<chain> mimir on Maya is set to 1 that means it is set manually by admin - so we skip this chain
	if isHaltedOnMayaAt == 1 {
		return false, false, nil
	}
	isChainHaltedOnMaya := isHaltedOnMayaAt > 1

	if !halt {
		// check TC mimirs
		for _, key := range tcMimirsToCheck {
			mimirVal := r.getTCMimir(key)
			if halt = mimirVal > 0 && mimirVal < tcHeight; halt {
				break
			}
		}
	}
	shouldHalt = !isChainHaltedOnMaya && halt    // true when chain is not halted and we should halt it
	shouldUnhalt := isChainHaltedOnMaya && !halt // true when chain is halted (automatically) and we should unhalt it
	if !shouldHalt && !shouldUnhalt {
		return false, false, nil
	}
	return true, shouldHalt, nil
}

func (r haltChainReporter) createExInfo(shouldHalt bool, chain common.Chain, from triggeredFrom) (ExInfo, error) {
	exInfoHalt := types.ExInfoHaltChain{
		Halt: shouldHalt,
	}
	buf, err := json.Marshal(exInfoHalt)
	if err != nil {
		return ExInfo{}, fmt.Errorf("fail to marshal haltchain exinfo to json: %w", err)
	}

	var relevantHeight int64
	relevantHeight, err = r.getRelevantHeight(from)
	if err != nil {
		return ExInfo{}, fmt.Errorf("fail to get relevant height for haltchain exinfo: %w", err)
	}
	exInfo := ExInfo{
		Height:   relevantHeight,
		ReasonId: types.HaltChainExInfoReasonId,
		Chain:    chain,
		Data:     string(buf),
	}
	return exInfo, nil
}
