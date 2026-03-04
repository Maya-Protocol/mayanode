package actors

import (
	"fmt"
	"strings"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/constants"

	zecrpc "gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/zcash/rpc"
	. "gitlab.com/mayachain/mayanode/test/simulation/actors/common"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

// InsolvencyActor is a simulation test actor designed to verify that Bifrost and
// MAYAChain's solvency checker correctly detects and handles on-chain insolvency.

// The actor follows a multi-step process for each chain it tests:

// 1.  **Setup:** It identifies the active Asgard vault and acquires a node account
//     that is part of that vault (and thus holds its keys) and a separate user
//     account for testing. This test assumes a single-node mocknet where the node's
//     address is the same as the Asgard vault's address.

// 2.  **Create Insolvency ("Steal"):** It creates an on-chain vs. Asgard vault state
//     discrepancy by removing funds from the Asgard account in a way that Bifrost's
//     block scanner will not observe.
//     -   **For UTXO Chains (BTC, ZEC):** It broadcasts a "fake consolidate"
//         transaction. This transaction has a `CONSOLIDATE` memo but sends the
//         primary output to a user address instead of back to the vault.
//         Bifrost's `getOutput` logic sees the `CONSOLIDATE` memo, looks for an
//         output to the sender (the vault), finds only the small change output,
//         and processes it as a harmless internal transaction, failing to observe
//         that the larger amount was sent elsewhere.
//     -   **For EVM Chains (ETH):** It broadcasts a tx with over-limit memo so
//         Bifrost drops observation.
//     -   **For THORChain:** It broadcasts a bank `MsgSend` with multiple coins
//         (`rune` + `tor`). THOR Bifrost currently only maps `rune`, so the
//         mixed-denom message is ignored by the scanner while funds move on-chain.

// 3.  **Verify Halt:** The actor then polls MAYAChain's Mimir until it confirms
//     that the `SolvencyHalt<Chain>Chain` key has been set to a maya chain height,
//     proving that the automated solvency checker has detected the discrepancy and
//     halted the chain.

// 4.  **Restore Solvency:** The actor uses the user account to send the "stolen"
//     funds back to the Asgard vault via a `DONATE` transaction. This makes the
//     on-chain balance match MAYAChain's expected balance again (including EVM
//     send-steal flows).

// 5.  **Verify Un-halt:** Finally, the actor polls Mimir again until the
//     `SolvencyHalt<Chain>Chain` key is set back to zero, confirming that the
//     system has automatically detected the restored solvency and resumed the chain.

////////////////////////////////////////////////////////////////////////////////////////
// InsolvencyActor
////////////////////////////////////////////////////////////////////////////////////////

type InsolvencyActor struct {
	Actor

	chain                    common.Chain
	asset                    common.Asset
	nodeClient               LiteChainClient
	userClient               LiteChainClient
	nodeAccount              *types.Account
	userAccount              *types.Account
	userL1Address            common.Address
	nodeL1Address            common.Address
	stolenAmount             cosmos.Uint
	insolvencyDurationBlocks int64
	solvencyDurationBlocks   int64
	solvencyStartAt          int64

	zecClient    ZECClient
	zecRpcClient *zecrpc.ZcashClient
}

// bumpArbBlock submits a zero-value self-transfer on ARB to force block production in mocknet.
func (a *InsolvencyActor) bumpArbBlock() {
	if !a.chain.Equals(common.ARBChain) || a.userAccount == nil {
		return
	}
	if a.userL1Address.IsEmpty() {
		a.Log().Debug().Msg("bumpArbBlock: user L1 address is empty")
		return
	}
	if _, err := Send(a.Log(), a.userAccount, a.userL1Address, a.asset, "tick", cosmos.ZeroUint()); err != nil {
		a.Log().Debug().Err(err).Msg("bumpArbBlock: failed to send tick tx")
	}
}

func NewInsolvencyActor(chain common.Chain) *Actor {
	a := &InsolvencyActor{
		Actor: Actor{
			Name:    fmt.Sprintf("Insolvency-%s", chain),
			Ops:     []Op{},
			Timeout: 5 * time.Minute,
		},
		chain:                    chain,
		asset:                    chain.GetGasAsset(),
		insolvencyDurationBlocks: 3,  // insolvency halt is active at least 3 maya blocks
		solvencyDurationBlocks:   20, // keep solvency stable for 20 maya blocks
	}

	a.SetLogger(a.Log().With().Stringer("asset", a.asset).Logger())

	// 1. Setup: Acquire accounts and find the active Asgard vault.
	a.Ops = append(a.Ops, a.setup)

	// 2. Steal: Send funds FROM the Asgard vault TO a user to trigger insolvency.
	a.Ops = append(a.Ops, a.stealFunds)

	// 3. Verify Halt: Wait for Bifrost/MAYANode to detect the insolvency and halt the chain via Mimir.
	a.Ops = append(a.Ops, a.verifyInsolvencyHalt)

	// 4. Verify it's still halted for the given number of blocks
	a.Ops = append(a.Ops, a.verifyInsolvencyHaltDuration)

	// 5. Restore: Send the funds back FROM the user TO the Asgard vault.
	a.Ops = append(a.Ops, a.restoreFunds)

	// 6. Verify Un-halt: Wait for the system to detect solvency and automatically un-halt the chain.
	a.Ops = append(a.Ops, a.verifySolvencyUnhalt)

	// 7. Verify post-unhalt stability for a few maya blocks.
	a.Ops = append(a.Ops, a.verifySolvencyDuration)

	// 8. Cleanup: Release the accounts.
	a.Ops = append(a.Ops, a.cleanup)

	return &a.Actor
}

////////////////////////////////////////////////////////////////////////////////////////
// Ops
////////////////////////////////////////////////////////////////////////////////////////

func (a *InsolvencyActor) setup(config *types.OpConfig) types.OpResult {
	// Skip ed25519 chains (ADA, XRD) because in mocknet:
	// - Node's mnemonic-derived ed25519 ≠ Vault's TSS-generated ed25519
	// - The node can't sign transactions for the vault's ed25519 address
	// - The "steal funds" mechanism won't work
	if a.chain.GetSigningAlgo() == common.SigningAlgoEd25519 {
		a.Log().Info().Msgf("Insolvency test for ed25519 chain %s not supported in mocknet", a.chain)
		return OpResult{
			Finish: true,
		}
	}
	for _, user := range config.UserAccounts {
		a.SetLogger(a.Log().With().Str("user", user.Name()).Logger())

		// skip users already being used
		if !user.Acquire() {
			continue
		}
		// Acquire a user account that will receive the "stolen" funds
		a.userAccount = user
		break
	}

	if a.userAccount == nil {
		a.Log().Info().Msg("No available user accounts to acquire, waiting...")
		return types.OpResult{
			Continue: false,
		}
	}

	// We have acquired a user account
	// Get the chain client
	var ok bool
	var err error
	a.userClient, ok = a.userAccount.ChainClients[a.asset.Chain]
	if !ok {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get user chain client for chain %s", a.chain),
			Finish: true,
		}
	}
	a.userL1Address, err = a.userAccount.GetAddress(a.chain)
	if err != nil {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get user L1 address for chain %s: %w", a.chain, err),
			Finish: true,
		}
	}

	// Find the active Asgard vault
	asgards, err := mayanode.GetVaults()
	if err != nil || len(asgards) == 0 {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get asgard vaults: %w", err),
			Finish: true,
		}
	}
	asgardVault := asgards[0]

	// Get the first node account to act as the vault signer
	a.nodeAccount = config.NodeAccounts[0]
	var asgardVaultPubKey string
	if asgardVault.PubKey == nil {
		asgardVaultPubKey = "nil"
	} else {
		asgardVaultPubKey = *asgardVault.PubKey
	}
	// This test only works when Asgard vault and Node vault are the same
	if asgardVaultPubKey != a.nodeAccount.PubKey(common.BASEChain).String() {
		err = fmt.Errorf("asgard pubkey (%s) is not the same as the node's pubkey (%s), this test won't work", asgardVaultPubKey, a.nodeAccount.PubKey(common.BASEChain))
		return types.OpResult{
			Error:  err,
			Finish: true,
		}
	}
	a.Log().Info().Msg("Node pubkey is the same as the Asgard vault pubkey - insolvency test can proceed.")

	// Get the Asgard/Node L1 address for the target chain
	// Note: ed25519 chains (ADA, XRD) are already excluded at the start of this function
	a.nodeL1Address, err = a.nodeAccount.PubKey(a.chain).GetAddress(a.asset.Chain)
	if err != nil {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get asgard L1 address for chain %s: %w", a.chain, err),
			Finish: true,
		}
	}

	// Log using secp256k1 pubkey as the main vault identifier
	a.Log().Info().
		Str("vault_pubkey", asgardVaultPubKey).
		Stringer("asgard_l1_address", a.nodeL1Address).
		Stringer("user_l1_address", a.userL1Address).
		Msg("Setup complete")

	// get the client chain client
	a.nodeClient, ok = a.nodeAccount.ChainClients[a.chain]
	if !ok {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get Node/Asgard chain client for chain %s", a.chain),
			Finish: true,
		}
	}

	if a.chain.Equals(common.ZECChain) {
		// get ZEC specific node clients
		a.zecClient, ok = a.nodeClient.(ZECClient)
		if !ok {
			return types.OpResult{
				Error:  fmt.Errorf("failed to cast node client to ZECClient for chain %s", a.chain),
				Finish: true,
			}
		}
		a.zecRpcClient = a.zecClient.GetZECClient()
	}

	// remain pending if no user is available
	return OpResult{
		Continue: true,
	}
}

func (a *InsolvencyActor) stealFunds(config *types.OpConfig) types.OpResult {
	a.Log().Info().Msg("Attempting to steal funds from Asgard vault to create insolvency...")

	nodeBalance, err := a.getNodeBalance()
	if err != nil {
		return types.OpResult{
			Error:  fmt.Errorf("failed to get asgard node balance for chain %s, err: %w", a.chain, err),
			Finish: true,
		}
	}

	if nodeBalance.IsZero() {
		return types.OpResult{
			Error:  fmt.Errorf("asgard node %s has no %s balance to steal", a.nodeL1Address, a.asset),
			Finish: true,
		}
	}

	// steal 10%
	a.stolenAmount = nodeBalance.QuoUint64(10)
	if a.stolenAmount.IsZero() {
		return types.OpResult{
			Error:  fmt.Errorf("calculated stolen amount is zero; node balance %s too small", nodeBalance),
			Finish: true,
		}
	}
	var txid string
	var stolen cosmos.Uint
	tooLongMemo := "X" + strings.Repeat("x", constants.MaxMayaMemoSize+1)

	switch {
	case a.chain.IsEVM():
		// EVM steal path: intentionally use an over-limit memo so Bifrost drops the tx observation.
		// This creates a deterministic wallet-vault gap to test insolvency halt detection.
		txid, stolen, err = a.sendStealToUser(a.stolenAmount, tooLongMemo)
		if err != nil {
			return types.OpResult{
				Error:  fmt.Errorf("failed to execute EVM send-steal transaction: %w", err),
				Finish: true,
			}
		}
		a.stolenAmount = stolen
		a.Log().Info().
			Str("txid", txid).
			Int("memo_size", len(tooLongMemo)).
			Stringer("stolen_amount", a.stolenAmount).
			Str("balances", a.getBalancesStr()).
			Int64("chain_height", a.getHeight()).
			Msg("Successfully broadcasted EVM send-steal transaction with over-limit memo")
		return types.OpResult{Continue: true}
	case a.chain.Equals(common.THORChain):
		// THORChain steal path:
		// Use MsgSend with rune+tor to make parser conversion fail on "tor".
		txid, stolen, err = a.sendThorMixedMsgSendSteal(a.stolenAmount)
		if err != nil {
			return types.OpResult{
				Error:  fmt.Errorf("failed to execute THORChain send-steal transaction: %w", err),
				Finish: true,
			}
		}
		a.stolenAmount = stolen
		a.Log().Info().
			Str("txid", txid).
			Stringer("stolen_amount", a.stolenAmount).
			Str("balances", a.getBalancesStr()).
			Int64("chain_height", a.getHeight()).
			Msg("Successfully broadcasted THORChain mixed MsgSend (rune+tor) send-steal transaction")
		return types.OpResult{Continue: true}
	case a.chain.IsUTXO():
		// UTXO steal path
		var txid string
		txid, err = Send(
			a.Log(),
			a.nodeAccount,   // From: The node account (which is the Asgard vault)
			a.userL1Address, // To: Our user address
			a.asset,
			"CONSOLIDATE", // 'fake' consolidation, only the change will be sent back to asgard
			a.stolenAmount,
		)
		if err != nil {
			return types.OpResult{
				Error:  fmt.Errorf("failed to execute 'steal' transaction: %w", err),
				Finish: true,
			}
		}
		a.Log().Info().Str("txid", txid).Stringer("stolen_amount", a.stolenAmount).Str("balances", a.getBalancesStr()).Int64("chain_height", a.getHeight()).Msg("Successfully broadcasted 'steal/burn' transaction")
		return types.OpResult{Continue: true}
	}

	a.Log().Info().Stringer("chain", a.chain).Msg("no \"steal\" method for this chain")
	return types.OpResult{
		Error:  fmt.Errorf("no steal method implemented for chain %s", a.chain),
		Finish: true,
	}
}

// sendStealToUser sends funds from the vault to a user with a caller-provided memo.
func (a *InsolvencyActor) sendStealToUser(target cosmos.Uint, memo string) (string, cosmos.Uint, error) {
	startBalance, err := a.getNodeBalance()
	if err != nil {
		return "", cosmos.ZeroUint(), fmt.Errorf("failed to get starting balance: %w", err)
	}

	txid, err := Send(a.Log(), a.nodeAccount, a.userL1Address, a.asset, memo, target)
	if err != nil {
		return "", cosmos.ZeroUint(), fmt.Errorf("failed to execute send-steal transaction: %w", err)
	}

	endBalance, err := a.getNodeBalance()
	if err != nil {
		return txid, cosmos.ZeroUint(), fmt.Errorf("failed to refresh balance after send-steal: %w", err)
	}

	stolen := cosmos.ZeroUint()
	if endBalance.LT(startBalance) {
		stolen = startBalance.Sub(endBalance)
	}
	if stolen.IsZero() {
		return txid, cosmos.ZeroUint(), fmt.Errorf("no balance delta detected after send-steal tx %s", txid)
	}

	return txid, stolen, nil
}

type thorSignerBroadcaster interface {
	SignAndBroadcast(msgs ...sdk.Msg) (string, error)
}

// sendThorMixedMsgSendSteal broadcasts a THOR MsgSend with mixed denoms
// (rune+tor) so Bifrost THOR parsing rejects observation, while the recipient
// wallet balance increases.
// This helper is THOR-only.
func (a *InsolvencyActor) sendThorMixedMsgSendSteal(target cosmos.Uint) (string, cosmos.Uint, error) {
	signerClient, ok := a.nodeClient.(thorSignerBroadcaster)
	if !ok {
		return "", cosmos.ZeroUint(), fmt.Errorf("node client does not support THOR SignAndBroadcast")
	}

	// Capture starting wallet balance to compute effective steal amount.
	startBalance, err := a.getNodeBalance()
	if err != nil {
		return "", cosmos.ZeroUint(), fmt.Errorf("failed to get starting balance: %w", err)
	}

	// Build a mixed-denom send (rune + tor) to trigger THOR message-parser blind spot.
	coins := sdk.NewCoins(
		sdk.NewCoin("rune", sdk.NewIntFromBigInt(target.BigInt())),
		// Any non-rune denom is enough to trigger parser rejection.
		sdk.NewCoin("tor", sdk.NewInt(1)),
	)
	msg := &banktypes.MsgSend{
		FromAddress: a.nodeL1Address.String(),
		ToAddress:   a.userL1Address.String(),
		Amount:      coins,
	}

	txid, err := signerClient.SignAndBroadcast(msg)
	if err != nil {
		return "", cosmos.ZeroUint(), fmt.Errorf("failed to execute THOR mixed MsgSend steal transaction: %w", err)
	}

	// Re-read wallet balance after broadcast and derive actual delta.
	endBalance, err := a.getNodeBalance()
	if err != nil {
		return txid, cosmos.ZeroUint(), fmt.Errorf("failed to refresh balance after THOR mixed MsgSend steal: %w", err)
	}

	stolen := cosmos.ZeroUint()
	if endBalance.LT(startBalance) {
		stolen = startBalance.Sub(endBalance)
	}
	if stolen.IsZero() {
		return txid, cosmos.ZeroUint(), fmt.Errorf("no balance delta detected after THOR mixed MsgSend steal tx %s", txid)
	}

	return txid, stolen, nil
}

func (a *InsolvencyActor) restoreFunds(config *types.OpConfig) types.OpResult {
	a.Log().Info().Msg("Attempting to restore funds to Asgard vault to resolve insolvency...")

	restoreAmount := a.stolenAmount
	if a.chain.IsEVM() {
		account, err := a.userClient.GetAccount(nil)
		if err != nil {
			return types.OpResult{
				Error:  fmt.Errorf("failed to get user account balance for chain %s: %w", a.chain, err),
				Finish: true,
			}
		}
		userBal := account.Coins.GetCoin(a.asset).Amount
		if userBal.IsZero() {
			return types.OpResult{
				Error:  fmt.Errorf("user account has no %s balance to restore", a.asset),
				Finish: true,
			}
		}
		if userBal.LT(restoreAmount) {
			restoreAmount = userBal
		}
	}

	txid, err := DepositL1(a.Log(), a.userClient, a.asset, "NOOP:novault", restoreAmount)
	if err != nil {
		return types.OpResult{
			Error:  fmt.Errorf("failed to execute 'restore' transaction: %w", err),
			Finish: true,
		}
	}

	a.Log().Info().
		Str("txid", txid).
		Stringer("stolen_amount", a.stolenAmount).
		Stringer("restored_amount", restoreAmount).
		Int64("chain_height", a.getHeight()).
		Str("balances", a.getBalancesStr()).
		Msg("Successfully broadcasted DONATE 'restore' transaction")

	return OpResult{
		Continue: true,
	}
}

func (a *InsolvencyActor) verifyInsolvencyHalt(config *OpConfig) OpResult {
	key := fmt.Sprintf("SolvencyHalt%sChain", a.asset.Chain.String())
	mimir, err := mayanode.GetMimirWithRef("SolvencyHalt%sChain", a.asset.Chain.String())
	if err != nil {
		a.Log().Error().Err(err).Str("key", key).Msg("failed to get mimir")
		return OpResult{
			Continue: false,
		}
	}
	insolvent := mimir > 0

	if insolvent {
		a.Log().Info().Bool("insolvent", insolvent).Str("balances", a.getBalancesStr()).Int64(key, mimir).Int64("chain_height", a.getHeight()).Msg("Insolvency detected as expected")
	}
	if !insolvent {
		// On ARB mocknet, force block production to allow solvency checks to progress.
		a.bumpArbBlock()
	}
	return OpResult{
		Continue: insolvent,
	}
}

func (a *InsolvencyActor) verifyInsolvencyHaltDuration(config *OpConfig) OpResult {
	key := fmt.Sprintf("SolvencyHalt%sChain", a.asset.Chain.String())
	mimir, err := mayanode.GetMimirWithRef("SolvencyHalt%sChain", a.asset.Chain.String())
	if err != nil {
		return OpResult{
			Error:  fmt.Errorf("failed to get mimir: %w", err),
			Finish: true,
		}
	}
	if mimir <= 1 {
		return OpResult{
			Error:  fmt.Errorf("mimir %q should be > 1 but is %d", key, mimir),
			Finish: true,
		}
	}
	mayaHeight, err := a.getMayaHeight()
	if err != nil {
		return OpResult{
			Error:  fmt.Errorf("failed to fetch maya height while checking insolvency duration: %w", err),
			Finish: true,
		}
	}
	finished := mimir+a.insolvencyDurationBlocks <= mayaHeight

	a.Log().Info().
		Bool("finished", finished).
		Int64("mimir", mimir).
		Int64("waitBlocks", a.insolvencyDurationBlocks).
		Str("balances", a.getBalancesStr()).
		Int64("maya_height", mayaHeight).
		Int64("chain_height", a.getHeight()).
		Msg("insolvency duration check progress")
	return types.OpResult{
		Continue: finished,
	}
}

func (a *InsolvencyActor) verifySolvencyUnhalt(config *OpConfig) OpResult {
	key := fmt.Sprintf("SolvencyHalt%sChain", a.asset.Chain.String())
	mimir, err := mayanode.GetMimirWithRef("SolvencyHalt%sChain", a.asset.Chain.String())
	if err != nil {
		a.Log().Error().Err(err).Str("key", key).Msg("failed to get mimir")
		return OpResult{
			Continue: false,
		}
	}
	solvent := mimir <= 0
	if solvent {
		a.Log().Info().Bool("solvent", solvent).Str("balances", a.getBalancesStr()).Int64(key, mimir).Int64("chain_height", a.getHeight()).Msg("Solvency restored")
	}
	if !solvent {
		// On ARB mocknet, force block production to allow solvency checks to progress.
		a.bumpArbBlock()
	}
	return OpResult{
		Continue: solvent,
	}
}

func (a *InsolvencyActor) verifySolvencyDuration(config *OpConfig) OpResult {
	key := fmt.Sprintf("SolvencyHalt%sChain", a.asset.Chain.String())
	mimir, err := mayanode.GetMimirWithRef("SolvencyHalt%sChain", a.asset.Chain.String())
	if err != nil {
		return OpResult{
			Error:  fmt.Errorf("failed to get mimir: %w", err),
			Finish: true,
		}
	}
	if mimir > 0 {
		return OpResult{
			Error:  fmt.Errorf("mimir %q should be <= 0 but is %d", key, mimir),
			Finish: true,
		}
	}

	mayaHeight, err := a.getMayaHeight()
	if err != nil {
		return OpResult{
			Error:  fmt.Errorf("failed to fetch maya height while checking solvency duration: %w", err),
			Finish: true,
		}
	}

	if a.solvencyStartAt == 0 {
		a.solvencyStartAt = mayaHeight
	}
	finished := mayaHeight >= a.solvencyStartAt+a.solvencyDurationBlocks

	a.Log().Info().
		Bool("finished", finished).
		Int64("mimir", mimir).
		Int64("waitBlocks", a.solvencyDurationBlocks).
		Int64("solvency_start_maya_height", a.solvencyStartAt).
		Str("balances", a.getBalancesStr()).
		Int64("maya_height", mayaHeight).
		Int64("chain_height", a.getHeight()).
		Msg("solvency duration check progress")

	if !finished {
		// On ARB mocknet, keep blocks flowing while validating post-unhalt stability.
		a.bumpArbBlock()
	}

	return OpResult{
		Continue: finished,
	}
}

func (a *InsolvencyActor) cleanup(config *types.OpConfig) types.OpResult {
	if a.userAccount != nil {
		a.userAccount.Release()
		a.userAccount = nil
		a.userL1Address = common.NoAddress
		a.Log().Info().Msg("Cleanup complete, accounts released")
	} else {
		a.Log().Info().Msg("Cleanup complete, no user account to release")
	}
	return types.OpResult{Finish: true}
}

// helper functions
func (a *InsolvencyActor) getNodeBalance() (cosmos.Uint, error) {
	var nodeBalance cosmos.Uint
	if a.chain.Equals(common.ZECChain) {
		bal, err := a.zecClient.GetZECClient().GetAddressBalance(a.nodeL1Address.String())
		if err != nil {
			return cosmos.ZeroUint(), fmt.Errorf("fail to get node ZEC balance for address %s: %w", a.nodeL1Address, err)
		}
		nodeBalance = cosmos.NewUint(bal)
	} else {
		// skip users that don't have from asset balance
		nodeAcct, err := a.nodeClient.GetAccount(nil)
		if err != nil {
			return cosmos.ZeroUint(), fmt.Errorf("fail to get node account for chain %s: %w", a.chain, err)
		}
		nodeBalance = nodeAcct.Coins.GetCoin(a.asset).Amount
	}
	if nodeBalance.IsZero() {
		return cosmos.ZeroUint(), fmt.Errorf("asgard vault %s has no %s balance to steal", a.nodeL1Address, a.asset)
	}
	return nodeBalance, nil
}

func (a *InsolvencyActor) getHeight() int64 {
	height, err := a.nodeClient.GetHeight()
	if err != nil {
		a.Log().Error().Err(err).Msg("client.GetHeight error")
		height = -1
	}
	return height
}

func (a *InsolvencyActor) getMayaHeight() (int64, error) {
	block, err := mayanode.GetBlock(0)
	if err != nil {
		return -1, fmt.Errorf("failed to get mayanode block: %w", err)
	}
	return block.Header.Height, nil
}

func (a *InsolvencyActor) getBalancesStr() string {
	var asgardStr, accountStr string
	asgards, err := mayanode.GetVaults()
	if err != nil {
		asgardStr = err.Error()
	} else {
		for _, coin := range asgards[0].Coins {
			var asset common.Asset
			asset, err = common.NewAsset(coin.Asset)
			if err != nil {
				continue
			}
			if a.asset.Equals(asset) {
				asgardStr = fmt.Sprintf("%s %s", coin.Amount, a.asset)
			}
		}
	}
	acctBal, err := a.getNodeBalance()
	if err != nil {
		accountStr = err.Error()
	} else {
		accountStr = acctBal.String()
	}
	return fmt.Sprintf("asgard_bal = %s, account_bal = %s", asgardStr, accountStr)
}
