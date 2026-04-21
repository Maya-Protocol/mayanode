package runners

import (
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"
	"gitlab.com/mayachain/mayanode/x/mayachain/types"
)

// SolvencyCheckProvider methods that a SolvencyChecker implementation should have
type SolvencyCheckProvider interface {
	GetHeight() (int64, error)
	ShouldReportSolvency(height int64) bool
	ReportSolvency(height int64) error
}

// SolvencyCheckRunner when a chain get marked as insolvent , and then get halt automatically , the chain client will stop scanning blocks , as a result , solvency checker will
// not report current solvency status to THORNode anymore, this method is to ensure that the chain client will continue to do solvency check even when the chain has been halted
func SolvencyCheckRunner(chain common.Chain,
	provider SolvencyCheckProvider,
	bridge mayaclient.MayachainBridge,
	stopper <-chan struct{},
	wg *sync.WaitGroup,
	backOffDuration time.Duration,
) {
	logger := log.Logger.With().Str("chain", chain.String()).Logger()
	logger.Info().Msg("start solvency check runner")
	defer func() {
		wg.Done()
		logger.Info().Msg("finish  solvency check runner")
	}()
	if provider == nil {
		logger.Error().Msg("solvency checker provider is nil")
		return
	}
	if backOffDuration == 0 {
		backOffDuration = constants.MayachainBlockTime
	}
	for {
		select {
		case <-stopper:
			return
		case <-time.After(backOffDuration):
			// check whether the chain is halted via mimir or not
			haltHeight, err := bridge.GetMimir(fmt.Sprintf("Halt%sChain", chain))
			if err != nil {
				logger.Err(err).Msg("fail to get chain halt height")
				continue
			}

			// check whether the chain is halted via solvency check
			solvencyHaltHeight, err := bridge.GetMimir(fmt.Sprintf("SolvencyHalt%sChain", chain))
			if err != nil {
				logger.Err(err).Msg("fail to get solvency halt height")
				continue
			}

			// when HaltHeight == 1 means admin halt the chain, no need to do solvency check
			// when Chain is not halted, the normal chain client will report solvency when it need to
			// But if SolvencyHalt<chain>Chain > 0 this means the chain is halted, and we need to report solvency here
			if haltHeight <= 1 && solvencyHaltHeight <= 0 {
				continue
			}

			currentBlockHeight, err := provider.GetHeight()
			if err != nil {
				logger.Err(err).Msg("fail to get current block height")
				break
			}
			if provider.ShouldReportSolvency(currentBlockHeight) {
				if err := provider.ReportSolvency(currentBlockHeight); err != nil {
					logger.Err(err).Msg("fail to report solvency")
				}
			}
		}
	}
}

// IsVaultSolvent checks whether the chain-specific portion of the vault is solvent.
// Vaults contain assets for all chains, so filter to the caller's chain before comparing
// the account balances.
func IsVaultSolvent(chain common.Chain, account common.Account, vault types.Vault, currentGasFee cosmos.Uint) bool {
	logger := log.Logger

	// mayanode allow 10x of MaxGas as the gap
	currentGasFee10x := currentGasFee.MulUint64(10)

	// Compare against vault expectations (treat absent wallet asset as zero)
	for _, asgardCoin := range vault.Coins {
		// Ignore assets from other chains
		if !asgardCoin.Asset.Chain.Equals(chain) {
			continue
		}

		walletAmt := cosmos.ZeroUint()
		walletCoin := account.Coins.GetCoin(asgardCoin.Asset)
		if walletCoin.IsEmpty() {
			logger.Info().Stringer("asset", asgardCoin.Asset).Stringer("amount", asgardCoin.Amount).Msg("asset exist in vault , but not in wallet, insolvent")
		} else {
			walletAmt = walletCoin.Amount
		}
		if walletAmt.GTE(asgardCoin.Amount) {
			continue
		}
		gap := asgardCoin.Amount.Sub(walletAmt)
		if asgardCoin.Asset.IsGasAsset() && gap.LT(currentGasFee10x) {
			continue
		}
		logger.Info().
			Stringer("chain", chain).
			Stringer("asset", asgardCoin.Asset).
			Stringer("asgard_amount", asgardCoin.Amount).
			Stringer("wallet_amount", walletAmt).
			Stringer("gap", gap).
			Msg("insolvency detected")
		return false
	}
	logger.Debug().
		Stringer("chain", chain).
		Stringer("vault", vault.Coins).
		Stringer("wallet", account.Coins).
		Stringer("currentGasFee10x", currentGasFee10x).
		Msg("vault is solvent")
	return true
}
