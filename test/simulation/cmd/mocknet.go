package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/rs/zerolog/log"

	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/config"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/evm"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/radix"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/utxo"
	"gitlab.com/mayachain/mayanode/x/mayachain"
	ttypes "gitlab.com/mayachain/mayanode/x/mayachain/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// Chain RPCs
////////////////////////////////////////////////////////////////////////////////////////

var chainRPCs = map[common.Chain]string{
	common.ARBChain:  "http://localhost:8547",
	common.BTCChain:  "http://localhost:18443",
	common.DASHChain: "http://localhost:19898",
	common.ETHChain:  "http://localhost:8545",
	// common.KUJIChain: "localhost:9092", // Removed from simulation tests
	common.THORChain: "localhost:9090",
	common.XRDChain:  "http://localhost:3333/core",
	common.ZECChain:  "http://localhost:18232",
}

////////////////////////////////////////////////////////////////////////////////////////
// Mocknet Mnemonics
////////////////////////////////////////////////////////////////////////////////////////

var (
	mocknetMasterMnemonic = strings.Repeat("master ", 23) + "notice"

	mocknetValidatorMnemonics = [...]string{
		strings.Repeat("dog ", 23) + "fossil",
		// strings.Repeat("cat ", 23) + "crawl",
		// strings.Repeat("fox ", 23) + "filter",
		// strings.Repeat("pig ", 23) + "quick",
	}

	mocknetUserMnemonics = [...]string{
		strings.Repeat("bird ", 23) + "asthma",
		strings.Repeat("deer ", 23) + "diesel",
		strings.Repeat("duck ", 23) + "face",
		strings.Repeat("fish ", 23) + "fade",
		strings.Repeat("frog ", 23) + "flat",
		strings.Repeat("goat ", 23) + "install",
		strings.Repeat("hawk ", 23) + "juice",
		strings.Repeat("lion ", 23) + "misery",
		strings.Repeat("mouse ", 23) + "option",
		strings.Repeat("mule ", 23) + "major",
		strings.Repeat("rabbit ", 23) + "rent",
		strings.Repeat("wolf ", 23) + "victory",
	}
)

////////////////////////////////////////////////////////////////////////////////////////
// Init
////////////////////////////////////////////////////////////////////////////////////////

func InitConfig(parallelism int) *OpConfig {
	if parallelism > len(mocknetUserMnemonics) {
		log.Fatal().Msg("parallelism exceeds number of user accounts")
	}
	log.Info().Msg("initializing mocknet simulation user accounts")

	c := &OpConfig{}
	mu := &sync.Mutex{}
	wg := &sync.WaitGroup{}
	sem := make(chan struct{}, 8)

	// since we reuse the bifrost mayaclient, load endpoints into config package
	os.Setenv("BIFROST_MAYACHAIN_CHAIN_HOST", "localhost:1317")
	os.Setenv("BIFROST_MAYACHAIN_CHAIN_RPC", "localhost:26657")
	config.Init()

	// validators
	for i, mnemonic := range mocknetValidatorMnemonics {
		wg.Add(1)
		sem <- struct{}{}
		go func(mnemonic string) {
			a := NewAccount(mnemonic, liteClientConstructors)
			mu.Lock()
			c.NodeAccounts = append(c.NodeAccounts, a)
			mu.Unlock()

			defer func() {
				<-sem
				wg.Done()
			}()

			// halt churning
			accAddr, err := a.PubKey(common.THORChain).GetMayaAddress()
			if err != nil {
				log.Error().Err(err).Msg("failed to get thor address")
			}
			mimir := mayachain.NewMsgMimir("HALTCHURNING", 1, accAddr)
			_, err = a.Mayachain.Broadcast(mimir)
			if err != nil {
				log.Error().Err(err).Msg("failed to broadcast mimir")
			}

			// only the first mnemonic is an active node at init
			if i != 0 {
				return
			}

			// default network fees on chains needing a window of blocks before bifrost sends
			defaultFees := []struct {
				chain common.Chain
				size  uint64
				rate  uint64
			}{
				{common.ETHChain, 80000, 300},
				{common.ARBChain, 70000, 100},
				{common.BTCChain, 1000, 4},
				{common.DASHChain, 1000, 4},
				{common.THORChain, 1, 2_000_000},
				{common.KUJIChain, 1, 200_000_000},
				{common.XRDChain, 1, 500_000_000_000_000_000},
				{common.ZECChain, 1, 85_000},
			}
			for _, fee := range defaultFees {
				log.Info().Msgf("posting %s network fee", fee.chain)
				for {
					_, err := a.Mayachain.PostNetworkFee(1, fee.chain, fee.size, fee.rate)
					if err == nil {
						break
					}
					if strings.Contains(err.Error(), "account sequence mismatch") {
						time.Sleep(2 * time.Second)
						continue
					}
					log.Error().Err(err).Msg("failed to post network fee")
					time.Sleep(2 * time.Second)
				}
			}
		}(mnemonic)
	}

	// users
	for _, mnemonic := range mocknetUserMnemonics[:parallelism] {
		wg.Add(1)
		sem <- struct{}{}
		go func(mnemonic string) {
			a := NewAccount(mnemonic, liteClientConstructors)
			mu.Lock()
			c.UserAccounts = append(c.UserAccounts, a)
			mu.Unlock()
			<-sem
			wg.Done()
		}(mnemonic)
	}

	// wait for all accounts to be created
	wg.Wait()

	// init Zcash Zec library
	err := zec.InitZec()
	if err != nil {
		log.Fatal().Err(err).Err(err).Msg("failed to init zec lib")
	}

	// fund all user accounts from master
	master := NewAccount(mocknetMasterMnemonic, liteClientConstructors)

	// wait for EVM chains to be funded by genesis script
	for chain := range liteClientConstructors {
		if chain.IsEVM() {
			waitForMasterFunding(master, chain, 2*time.Minute, sdk.ZeroUint())
		}
	}

	// wait for DASH to be funded by the Dash genesis script (it happens after quorum setup)
	if len(c.UserAccounts) > 0 {
		requiredDash := sdk.NewUint(uint64(len(c.UserAccounts)) * 200 * common.One)
		waitForMasterFunding(master, common.DASHChain, 10*time.Minute, requiredDash)
	} else {
		waitForMasterFunding(master, common.DASHChain, 10*time.Minute, sdk.ZeroUint())
	}

	// Fund XRD master account from faucet if needed
	if radixClient, ok := master.ChainClients[common.XRDChain]; ok {
		log.Info().Msg("checking XRD master account balance")
		account, err := radixClient.GetAccount(nil)
		if err != nil {
			log.Error().Err(err).Msg("failed to get XRD master account")
		} else {
			xrdBalance := account.Coins.GetCoin(common.XRDAsset).Amount
			if xrdBalance.IsZero() {
				log.Info().Msg("XRD master account has zero balance, funding from faucet...")

				// Type assert to get the radix client
				if radixClientTyped, ok := radixClient.(*radix.Client); ok {
					err := radixClientTyped.FundFromFaucetWithRetry(3)
					if err != nil {
						log.Fatal().Err(err).Msg("failed to fund XRD master account from faucet - cannot proceed with user funding")
					} else {
						log.Info().Msg("successfully funded XRD master account from faucet")

						// Verify the funding worked
						time.Sleep(2 * time.Second) // Give it a moment to process
						account, err = radixClient.GetAccount(nil)
						if err == nil {
							xrdBalance = account.Coins.GetCoin(common.XRDAsset).Amount
							log.Info().
								Str("balance", xrdBalance.String()).
								Msg("XRD master account balance after faucet funding")
						}
					}
				} else {
					log.Error().Msg("failed to type assert radix client")
				}
			} else {
				log.Info().
					Str("balance", xrdBalance.String()).
					Msg("XRD master account already has balance")
			}
		}
	}

	// log all configured tokens, their decimals, and master balance
	for chain := range liteClientConstructors {
		account, err := master.ChainClients[chain].GetAccount(nil)
		if err != nil {
			log.Fatal().Stringer("chain", chain).Err(err).Msg("failed to get master account")
		}
		for _, coin := range account.Coins {
			var address common.Address
			address, err = master.GetAddress(chain)
			if err != nil {
				log.Fatal().Err(err).Stringer("chain", chain).Msg("failed getaddress")
			}
			ctxLog := log.Info().
				Stringer("chain", chain).
				Stringer("asset", coin.Asset).
				Stringer("address", address).
				Str("amount", coin.Amount.String())

			// on evm chains, also wait for token to be deployed and log token decimals for debugging
			if chain.IsEVM() && !coin.Asset.IsGasAsset() {
				token, found := evm.Tokens(chain)[coin.Asset]
				if !found {
					log.Fatal().Stringer("asset", coin.Asset).Stringer("chain", chain).Msg("asset not found in token list")
				}
				evmClient, ok := master.ChainClients[chain].(*evm.Client)
				if !ok {
					log.Fatal().Stringer("chain client is not instance of evm %s", chain)
				}

				var isDeployed bool
				for range 30 {
					isDeployed, err = evmClient.IsContractDeployed(token.Address)
					if err != nil {
						log.Fatal().Err(err).Msg("failed to check contract deployment")
					}
					if isDeployed {
						break
					}
					log.Info().
						Str("token", token.Address).
						Stringer("asset", coin.Asset).
						Stringer("chain", chain).
						Msg("contract not deployed ... waiting 2 sec")
					time.Sleep(2 * time.Second)
				}
				if !isDeployed {
					log.Fatal().Str("token", token.Address).Stringer("asset", coin.Asset).Stringer("chain", chain).Msg("contract not deployed")
				}

				tokenDecimals, err := evmClient.GetTokenDecimals(token.Address)
				if err != nil {
					log.Fatal().Err(err).Msg("failed to get token decimals")
				}

				// sanity check our configured token decimals
				if tokenDecimals != token.Decimals {
					log.Fatal().
						Int("actual", tokenDecimals).
						Int("configured", token.Decimals).
						Stringer("chain", chain).
						Stringer("asset", coin.Asset).
						Err(err).
						Msg("token decimals mismatch")
				}

				ctxLog = ctxLog.Int("decimals", tokenDecimals)
			}

			// log balance
			ctxLog.Msg("master account balance")
		}
	}

	// master account is also mimir admin
	c.AdminAccount = master

	// fund all user accounts with MAYA (cacao)
	for _, user := range c.UserAccounts {
		fundUserMayaAccount(master, user)
	}

	utxo.MaxUtxosToSpend = 1000 // allow spending many utxos for funding
	// fund user accounts with one goroutine per chain
	wg = &sync.WaitGroup{}
	for _, chain := range common.AllChains {
		var chainSeedAmount cosmos.Uint
		switch chain {
		case common.BTCChain:
			chainSeedAmount = sdk.NewUint(400 * common.One)
		case common.ARBChain:
			chainSeedAmount = sdk.NewUint(75 * common.One) // 12 users × 75 = 900 ETH (fits in 950 ETH master balance)
		case common.ETHChain:
			chainSeedAmount = sdk.NewUint(150 * common.One) // 12 users × 150 = 1800 ETH (fits in 2000 ETH master balance)
		case common.DASHChain, common.ZECChain:
			chainSeedAmount = sdk.NewUint(400 * common.One)
		case common.THORChain:
			chainSeedAmount = sdk.NewUint(2000 * common.One)
		case common.XRDChain:
			chainSeedAmount = sdk.NewUint(2000 * common.One)
		default:
			continue // all other chains currently unsupported
		}

		wg.Add(1)
		go func(chain common.Chain, amount sdk.Uint) {
			defer wg.Done()
			fundUserChainAccounts(master, c.UserAccounts, chain, amount)
		}(chain, chainSeedAmount)
	}
	wg.Wait()
	utxo.MaxUtxosToSpend = 20 // back to default

	return c
}

////////////////////////////////////////////////////////////////////////////////////////
// Helpers
////////////////////////////////////////////////////////////////////////////////////////

func waitForMasterFunding(master *Account, chain common.Chain, timeout time.Duration, minAmount sdk.Uint) {
	client, ok := master.ChainClients[chain]
	if !ok {
		log.Warn().Stringer("chain", chain).Msg("no chain client found for chain, skipping funding wait")
		return
	}

	log.Info().Stringer("chain", chain).Msg("waiting for master account to be funded")
	deadline := time.Now().Add(timeout)
	for {
		account, err := client.GetAccount(nil)
		if err == nil {
			for _, coin := range account.Coins {
				if coin.Asset.IsGasAsset() {
					if minAmount.IsZero() && coin.Amount.GT(sdk.ZeroUint()) {
						log.Info().Stringer("chain", chain).Msg("master account funded")
						return
					}
					if !minAmount.IsZero() && coin.Amount.GTE(minAmount) {
						log.Info().
							Stringer("chain", chain).
							Stringer("have", coin.Amount).
							Stringer("need", minAmount).
							Msg("master account funded")
						return
					}
					if !minAmount.IsZero() {
						log.Info().
							Stringer("chain", chain).
							Stringer("have", coin.Amount).
							Stringer("need", minAmount).
							Msg("waiting for master account funding")
					}
				}
			}
		} else {
			log.Debug().Stringer("chain", chain).Err(err).Msg("failed to get master account; retrying")
		}

		if time.Now().After(deadline) {
			log.Fatal().Stringer("chain", chain).Msg("timed out waiting for genesis funding")
		}
		time.Sleep(5 * time.Second)
	}
}

func fundUserChainAccounts(master *Account, users []*Account, chain common.Chain, amount sdk.Uint) {
	for _, user := range users {
		fundUserChainAccount(master, user, chain, amount)
	}
}

func fundUserChainAccount(master, user *Account, chain common.Chain, amount sdk.Uint) {
	// Special handling for XRD - fund from faucet instead of master transfer
	if chain == common.XRDChain {
		userClient, ok := user.ChainClients[chain]
		if !ok {
			log.Warn().Stringer("chain", chain).Msg("no chain client found for user, skipping funding")
			return
		}

		// Type assert to get the radix client
		if radixClient, ok := userClient.(*radix.Client); ok {
			log.Info().
				Str("account", user.Name()).
				Stringer("chain", chain).
				Msg("funding user from XRD faucet")

			err := radixClient.FundFromFaucetWithRetry(3)
			if err != nil {
				log.Error().
					Err(err).
					Str("account", user.Name()).
					Stringer("chain", chain).
					Msg("failed to fund user from faucet")
				return
			}

			// Verify the funding worked
			time.Sleep(1 * time.Second)
			account, err := userClient.GetAccount(nil)
			if err == nil {
				xrdBalance := account.Coins.GetCoin(common.XRDAsset).Amount
				amountFloat := float64(xrdBalance.Uint64()) / float64(common.One)
				log.Info().
					Str("account", user.Name()).
					Stringer("chain", chain).
					Str("balance", xrdBalance.String()).
					Str("amount", fmt.Sprintf("%08f", amountFloat)).
					Msg("user account funded from faucet successfully")
			}
		} else {
			log.Error().
				Str("account", user.Name()).
				Stringer("chain", chain).
				Msg("failed to type assert radix client for user")
		}
		return
	}

	// Regular funding logic for non-XRD chains
	// Check if the chain client exists in the map
	client, ok := master.ChainClients[chain]
	if !ok {
		log.Warn().Stringer("chain", chain).Msg("no chain client found for chain, skipping funding")
		return
	}

	// build tx
	addr, err := user.GetAddress(chain)
	if err != nil {
		log.Error().Err(err).Stringer("chain", chain).Msg("failed to get address, skipping funding")
		return
	}

	from, err := master.GetAddress(chain)
	if err != nil {
		log.Error().Err(err).Stringer("chain", chain).Msg("fail to get address for master pubkey")
		return
	}

	tx := SimTx{
		Chain:     chain,
		ToAddress: addr,
		Coin:      common.NewCoin(chain.GetGasAsset(), amount),
		Memo:      fmt.Sprintf("SIMULATION:%s", user.Name()),
	}

	// sign tx (with a small retry loop for DASH while wallet rescan catches up)
	maxAttempts := 1
	if chain.Equals(common.DASHChain) {
		maxAttempts = 5
	}

	var signed []byte
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			time.Sleep(2 * time.Second)
		}

		log.Debug().
			Stringer("chain", chain).
			Stringer("from", from).
			Stringer("to", tx.ToAddress).
			Str("amount", amount.String()).
			Int("attempt", attempt).
			Msg("signing funding transaction")

		signed, err = client.SignTx(tx)
		if err == nil {
			break
		}

		if attempt == maxAttempts {
			log.Error().Err(err).Stringer("chain", chain).Msgf("failed to sign master tx, skipping funding: %s → %s (%d)", from, tx.ToAddress, tx.Coin.Amount.Uint64())
			return
		}

		log.Warn().
			Err(err).
			Stringer("chain", chain).
			Stringer("from", from).
			Stringer("to", tx.ToAddress).
			Int("attempt", attempt).
			Msg("retrying funding transaction signing")
	}

	// broadcast tx
	log.Debug().
		Stringer("chain", chain).
		Msg("broadcasting funding transaction")

	txid, err := client.BroadcastTx(signed)
	if err != nil {
		log.Error().Err(err).
			Str("account", user.Name()).
			Stringer("chain", chain).
			Stringer("address", addr).
			Stringer("from", from).
			Str("amount", amount.String()).
			Msg("failed to broadcast funding tx, skipping funding")
		return
	}

	amountFloat := float64(amount.Uint64()) / float64(common.One)
	log.Info().
		Str("txid", txid).
		Str("account", user.Name()).
		Stringer("chain", chain).
		Stringer("from", from).
		Stringer("to", addr).
		Str("amount", fmt.Sprintf("%08f", amountFloat)).
		Msg("account funded successfully")
}

func fundUserMayaAccount(master, user *Account) {
	masterMayaAddress, err := master.GetMayaAddress()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to get master maya address")
	}

	// skip seeding user if mayachain account has balance
	userMayaAddress, err := user.GetAddress(common.BASEChain)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to get user maya address")
	}
	coins, _ := mayanode.GetBalances(userMayaAddress)
	if len(coins) > 0 {
		log.Info().Str("account", user.Name()).Msg("user has cacao, skipping seed")
		return
	}

	// seed mayachain account
	userMayaAccAddress, err := user.GetMayaAddress()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to get user maya address")
	}
	seedAmount := sdk.NewInt(1000000 * common.One) // zlyzol: added 3 zeros
	seedAmountFloat := float64(seedAmount.Uint64()) / float64(common.One)
	tx := &ttypes.MsgSend{
		FromAddress: masterMayaAddress,
		ToAddress:   userMayaAccAddress,
		Amount:      sdk.NewCoins(sdk.NewCoin("cacao", seedAmount)),
	}
	mayaTxid, err := master.Mayachain.Broadcast(tx)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to broadcast tx")
	}
	log.Info().
		Stringer("txid", mayaTxid).
		Str("account", user.Name()).
		Stringer("chain", common.BASEChain).
		Stringer("address", userMayaAccAddress).
		Str("amount", fmt.Sprintf("%08f", seedAmountFloat)).
		Msg("account funded")
}
