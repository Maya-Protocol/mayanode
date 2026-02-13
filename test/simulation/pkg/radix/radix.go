package radix

import (
	"crypto/ecdsa"
	"fmt"
	"strings"
	"time"

	ecrypto "github.com/ethereum/go-ethereum/crypto"

	"github.com/cosmos/cosmos-sdk/crypto/codec"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	auth "github.com/microsoft/kiota-abstractions-go/authentication"
	http "github.com/microsoft/kiota-http-go"
	apiclient "github.com/radixdlt/maya/radix_core_api_client"
	ret "github.com/radixdlt/radix-engine-toolkit-go/v2/radix_engine_toolkit_uniffi"

	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/radix/coreapi"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/radix/decimal"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/radix/router"
	"gitlab.com/mayachain/mayanode/bifrost/pkg/chainclients/radix/types"
	"gitlab.com/mayachain/mayanode/common"
	"gitlab.com/mayachain/mayanode/common/cosmos"
	"gitlab.com/mayachain/mayanode/common/tokenlist"
	"gitlab.com/mayachain/mayanode/test/simulation/pkg/mayanode"
	. "gitlab.com/mayachain/mayanode/test/simulation/pkg/types"
)

////////////////////////////////////////////////////////////////////////////////////////
// Constants
////////////////////////////////////////////////////////////////////////////////////////

const (
	RadixDecimals = 18
	// Transaction validity epoch range (matching smoke test)
	// Use a wide epoch window to ensure transactions don't expire on fast localnet
	StartEpochInclusive uint64 = 1
	EndEpochExclusive   uint64 = 5000
	TipPercentage       uint16 = 0
)

////////////////////////////////////////////////////////////////////////////////////////
// Helpers
////////////////////////////////////////////////////////////////////////////////////////

// MayaSubunitsToRadixDecimalSubunits converts Maya subunits (1e8) to Radix decimal subunits (1e18)
func MayaSubunitsToRadixDecimalSubunits(mayaSubunits cosmos.Uint) cosmos.Uint {
	return mayaSubunits.MulUint64(1e10) // 1e8 -> 1e18
}

// DecimalSubunitsToMayaRoundingDown converts Radix decimal subunits (1e18) to Maya subunits (1e8)
func DecimalSubunitsToMayaRoundingDown(radixSubunits cosmos.Uint) cosmos.Uint {
	return radixSubunits.QuoUint64(1e10) // 1e18 -> 1e8
}

////////////////////////////////////////////////////////////////////////////////////////
// Client
////////////////////////////////////////////////////////////////////////////////////////

type Client struct {
	chain           common.Chain
	coreAPI         *coreapi.CoreApiWrapper
	network         types.Network
	keys            *ExKeys
	privKey         *ecdsa.PrivateKey
	pubKey          common.PubKey
	address         common.Address
	tokensBySymbol  map[string]tokenlist.RadixToken
	xrdResourceAddr string       // Correct XRD resource address for the network
	vaultAddress    *ret.Address // Vault address for router deposits (cached)
	hasFaucetFunds  bool         // Track if account has been funded from faucet
	nextNonce       uint32       // Incrementing nonce counter (like smoke test)
}

var _ LiteChainClient = &Client{}

func NewConstructor(host string) LiteChainClientConstructor {
	return func(chain common.Chain, keys *ExKeys) (LiteChainClient, error) {
		return NewClient(chain, host, keys)
	}
}

func NewClient(chain common.Chain, host string, keys *ExKeys) (LiteChainClient, error) {
	// Extract the private key
	privateKey, err := keys.GetPrivateKey()
	if err != nil {
		return nil, fmt.Errorf("fail to get private key: %w", err)
	}

	// Derive the public key
	pk, err := codec.ToTmPubKeyInterface(privateKey.PubKey())
	if err != nil {
		return nil, fmt.Errorf("fail to get tm pub key: %w", err)
	}
	pubKey, err := common.NewPubKeyFromCrypto(pk)
	if err != nil {
		return nil, fmt.Errorf("fail to get pub key: %w", err)
	}

	// Get pubkey address for the chain
	address, err := pubKey.GetAddress(chain)
	if err != nil {
		return nil, fmt.Errorf("fail to get address from pubkey(%s): %w", pk, err)
	}

	// Determine network
	network := types.NetworkFromChainNetwork(common.CurrentChainNetwork)

	// Create Radix Core API client
	radixApiClient, err := CreateRadixCoreApiClient(host)
	if err != nil {
		return nil, fmt.Errorf("failed to create Radix API client: %w", err)
	}

	coreApiWrapper := coreapi.NewCoreApiWrapper(radixApiClient, network, 30*time.Second)

	// Get correct XRD resource address based on network
	var xrdResourceAddr string
	if network.Id == 240 { // Localnet/MockNet
		// Use known addresses for localnet
		knownAddr := ret.GetKnownAddresses(network.Id)
		xrdResourceAddr = knownAddr.ResourceAddresses.Xrd.AddressString()
	} else {
		// For other networks, use tokenlist
		for _, token := range tokenlist.GetRadixTokenList(common.LatestVersion) {
			if token.Symbol == "XRD" {
				xrdResourceAddr = token.Address
				break
			}
		}
	}

	// Initialize token list
	tokensBySymbol := make(map[string]tokenlist.RadixToken)
	for _, token := range tokenlist.GetRadixTokenList(common.LatestVersion) {
		if token.Symbol == "XRD" {
			// Override XRD address with the correct one for the network
			token.Address = xrdResourceAddr
			tokensBySymbol[token.Symbol] = token
		} else {
			tokensBySymbol[strings.ToUpper(fmt.Sprintf("%s-%s", token.Symbol, token.Address))] = token
		}
	}

	// Convert to ECDSA private key
	ecdsaPrivKey, err := ecrypto.ToECDSA(privateKey.Bytes())
	if err != nil {
		return nil, fmt.Errorf("failed to convert private key: %w", err)
	}

	client := &Client{
		chain:           chain,
		coreAPI:         &coreApiWrapper,
		network:         network,
		keys:            keys,
		privKey:         ecdsaPrivKey,
		pubKey:          pubKey,
		address:         address,
		tokensBySymbol:  tokensBySymbol,
		xrdResourceAddr: xrdResourceAddr,
		nextNonce:       1, // Initialize nonce counter (like smoke test)
	}

	// Note: Faucet funding is now handled explicitly by the caller
	// This allows for better error handling and retry logic

	return client, nil
}

func CreateRadixCoreApiClient(baseUrl string) (*apiclient.RadixCoreApiClient, error) {
	adapter, err := http.
		NewNetHttpRequestAdapterWithParseNodeFactoryAndSerializationWriterFactoryAndHttpClient(
			&auth.AnonymousAuthenticationProvider{},
			nil,
			nil,
			http.GetDefaultClient(
				http.NewRetryHandler(),
				http.NewRedirectHandler(),
				http.NewParametersNameDecodingHandler(),
				http.NewUserAgentHandler(),
				http.NewHeadersInspectionHandler(),
			),
		)
	if err != nil {
		return nil, err
	}
	adapter.SetBaseUrl(baseUrl)
	return apiclient.NewRadixCoreApiClient(adapter), nil
}

////////////////////////////////////////////////////////////////////////////////////////
// Faucet Funding
////////////////////////////////////////////////////////////////////////////////////////

// FundFromFaucetWithRetry attempts to fund the account from faucet with retry logic
func (c *Client) FundFromFaucetWithRetry(maxRetries int) error {
	var lastErr error
	backoff := time.Second

	for i := 0; i < maxRetries; i++ {
		if i > 0 {
			// Log retry attempt
			backoff *= 2 // Exponential backoff
			if backoff > 30*time.Second {
				backoff = 30 * time.Second // Cap at 30 seconds
			}
			time.Sleep(backoff)
		}

		err := c.FundFromFaucet()
		if err == nil {
			return nil // Success!
		}
		lastErr = err
	}

	return fmt.Errorf("failed to fund from faucet after %d attempts: %w", maxRetries, lastErr)
}

// FundFromFaucet requests XRD from the Radix faucet for this account
// This is similar to how smoke tests fund accounts (test/smoke/chains/radix.py)
func (c *Client) FundFromFaucet() error {
	knownAddresses := ret.GetKnownAddresses(c.network.Id)
	xrdAddress := knownAddresses.ResourceAddresses.Xrd

	// Derive account address from public key
	pubKeyBytes, err := c.pubKey.Bytes()
	if err != nil {
		return fmt.Errorf("failed to get public key bytes: %w", err)
	}
	// Use full 33-byte compressed secp256k1 key (including prefix byte)
	retPubKey := ret.PublicKeySecp256k1{Value: pubKeyBytes}
	accountAddress, err := ret.AddressPreallocatedAccountAddressFromPublicKey(retPubKey, c.network.Id)
	if err != nil {
		return fmt.Errorf("failed to derive account address: %w", err)
	}

	// Build faucet manifest using ManifestBuilder convenience methods
	builder := ret.NewManifestV1Builder()
	builder, err = builder.FaucetLockFee()
	if err != nil {
		return fmt.Errorf("failed to add faucet_lock_fee to manifest: %w", err)
	}
	builder, err = builder.FaucetFreeXrd()
	if err != nil {
		return fmt.Errorf("failed to add faucet_free_xrd to manifest: %w", err)
	}

	// TAKE_ALL_FROM_WORKTOP xrd_address Bucket("bucket")
	bucket := ret.ManifestBuilderBucket{Name: "bucket"}
	builder, err = builder.TakeAllFromWorktop(xrdAddress, bucket)
	if err != nil {
		return fmt.Errorf("failed to add take_all_from_worktop to manifest: %w", err)
	}

	// CALL_METHOD account "deposit_batch" Array<Bucket>(Bucket("bucket"))
	buckets := []ret.ManifestBuilderBucket{bucket}
	builder, err = builder.AccountDepositBatch(accountAddress, buckets)
	if err != nil {
		return fmt.Errorf("failed to add deposit_batch to manifest: %w", err)
	}

	manifest := builder.Build(c.network.Id)

	// Submit the faucet transaction
	header := ret.TransactionHeaderV1{
		NetworkId:           c.network.Id,
		StartEpochInclusive: StartEpochInclusive,
		EndEpochExclusive:   EndEpochExclusive,
		Nonce:               c.nextNonce,
		NotaryPublicKey:     retPubKey,
		NotaryIsSignatory:   true,
		TipPercentage:       TipPercentage,
	}
	c.nextNonce++ // Increment nonce for next transaction

	intent := ret.NewIntentV1(header, manifest, ret.MessageV1None{})
	signedIntent := ret.NewSignedTransactionIntentV1(intent, []ret.SignatureWithPublicKeyV1{})

	signedIntentHash, err := signedIntent.Hash()
	if err != nil {
		return fmt.Errorf("failed to get signed intent hash: %w", err)
	}

	retPrivKey, err := ret.NewPrivateKey(c.privKey.D.Bytes(), ret.CurveSecp256k1)
	if err != nil {
		return fmt.Errorf("failed to create RET private key: %w", err)
	}
	signature := retPrivKey.SignToSignature(signedIntentHash.AsHash())

	notarizedTransaction := ret.NewNotarizedTransactionV1(signedIntent, signature)
	notarizedTransactionBytes, err := notarizedTransaction.ToPayloadBytes()
	if err != nil {
		return fmt.Errorf("failed to compile faucet transaction: %w", err)
	}

	err = c.coreAPI.SubmitTransaction(notarizedTransactionBytes)
	if err != nil {
		return fmt.Errorf("failed to submit faucet transaction: %w", err)
	}

	intentHash, err := notarizedTransaction.IntentHash()
	if err != nil {
		return fmt.Errorf("failed to get faucet transaction intent hash: %w", err)
	}
	intentHashString := intentHash.AsStr()

	// Poll for transaction status with 30 second timeout
	maxWait := time.Now().Add(30 * time.Second)
	var lastErr error
	for time.Now().Before(maxWait) {
		// Wait a bit before checking status
		time.Sleep(1 * time.Second)

		// Query the transaction status
		status, err := c.coreAPI.GetTransactionStatus(intentHashString)
		if err == nil {
			// Check if committed successfully
			if strings.Contains(status, "CommittedSuccess") {
				// Transaction successfully committed
				break
			}
			// Check if committed with failure
			if strings.Contains(status, "CommittedFailure") || strings.Contains(status, "Rejected") {
				return fmt.Errorf("faucet transaction %s failed with status: %s", intentHashString, status)
			}
			// Otherwise it's pending, continue waiting
		} else {
			// Save the last error but continue polling (transaction might not be indexed yet)
			lastErr = err
		}
	}

	// If we timed out waiting for commit, return an error
	if time.Now().After(maxWait) {
		if lastErr != nil {
			return fmt.Errorf("faucet transaction %s did not get committed within 30 seconds (last error: %w)", intentHashString, lastErr)
		}
		return fmt.Errorf("faucet transaction %s did not get committed within 30 seconds", intentHashString)
	}

	// Mark that this account has been funded from faucet
	c.hasFaucetFunds = true

	return nil
}

////////////////////////////////////////////////////////////////////////////////////////
// LiteChainClient Implementation
////////////////////////////////////////////////////////////////////////////////////////

func (c *Client) GetAccount(pkey *common.PubKey) (*common.Account, error) {
	// Use the client's configured key if no key is provided
	pubKey := c.pubKey
	if pkey != nil {
		pubKey = *pkey
	}

	// Get the address for this public key
	address, err := pubKey.GetAddress(c.chain)
	if err != nil {
		return nil, fmt.Errorf("failed to get address from pubkey: %w", err)
	}

	// Get XRD token info
	xrdToken, found := c.tokensBySymbol["XRD"]
	if !found {
		return nil, fmt.Errorf("XRD token not found in token list")
	}

	// Query the balance from the Radix network
	balance, err := c.coreAPI.GetAccountBalance(address.String(), xrdToken.Address)
	if err != nil {
		// Log the error but don't fail - return zero balance
		// This is common for new accounts that haven't been funded yet
		balance = cosmos.ZeroUint()
	}

	// Create XRD asset
	xrdAsset := common.Asset{
		Chain:  common.XRDChain,
		Symbol: "XRD",
		Ticker: "XRD",
		Synth:  false,
	}

	// Create coins array with the XRD balance
	xrdCoins := common.NewCoins(
		common.NewCoin(xrdAsset, balance),
	)

	return &common.Account{
		Sequence:      0,
		AccountNumber: 0,
		Coins:         xrdCoins,
		HasMemoFlag:   false,
	}, nil
}

func (c *Client) SignTx(tx SimTx) ([]byte, error) {
	// Validate token is known
	token, found := c.tokensBySymbol[strings.ToUpper(tx.Coin.Asset.Symbol.String())]
	if !found {
		return nil, fmt.Errorf("unknown token: %s", tx.Coin.Asset.Symbol.String())
	}

	// Convert amount to Radix decimal subunits
	amountInDecimalSubunits := MayaSubunitsToRadixDecimalSubunits(tx.Coin.Amount)

	// Round down to match token decimals
	decimalsDiff := cosmos.NewUint(uint64(RadixDecimals - token.Decimals))
	if !decimalsDiff.IsZero() {
		roundingFactor := cosmos.NewUint(1)
		for i := uint64(0); i < decimalsDiff.Uint64(); i++ {
			roundingFactor = roundingFactor.MulUint64(10)
		}
		amountInDecimalSubunits = amountInDecimalSubunits.QuoUint64(roundingFactor.Uint64()).MulUint64(roundingFactor.Uint64())
	}

	decimalAmount, err := decimal.UintSubunitsToDecimal(amountInDecimalSubunits)
	if err != nil {
		return nil, fmt.Errorf("failed to create decimal amount: %w", err)
	}

	// Check if this is a Maya router deposit (memo starts with +, =, or trade+)
	// If so, build a router deposit manifest instead of a simple transfer
	var manifest *ret.TransactionManifestV1
	if strings.HasPrefix(tx.Memo, "+") || strings.HasPrefix(tx.Memo, "=") || strings.HasPrefix(tx.Memo, "trade+") {
		// Maya router deposit
		manifest, err = c.buildMayaRouterDepositManifest(token.Address, tx.ToAddress.String(), decimalAmount, tx.Memo)
	} else {
		// Simple transfer
		manifest, err = c.buildTransferManifest(token.Address, tx.ToAddress.String(), decimalAmount)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to build manifest: %w", err)
	}

	// Create transaction header
	pubKeyBytes, err := c.pubKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get public key bytes: %w", err)
	}
	retPubKey := ret.PublicKeySecp256k1{Value: pubKeyBytes}
	header := ret.TransactionHeaderV1{
		NetworkId:           c.network.Id,
		StartEpochInclusive: StartEpochInclusive,
		EndEpochExclusive:   EndEpochExclusive,
		Nonce:               c.nextNonce,
		NotaryPublicKey:     retPubKey,
		NotaryIsSignatory:   true,
		TipPercentage:       TipPercentage,
	}
	c.nextNonce++ // Increment nonce for next transaction

	// Create intent
	message := ret.MessageV1PlainText{Value: ret.PlainTextMessageV1{Message: ret.MessageContentV1Str{Value: tx.Memo}}}
	intent := ret.NewIntentV1(header, manifest, message)

	// Create signed intent (no pre-signatures needed, notary will sign)
	signedIntent := ret.NewSignedTransactionIntentV1(intent, []ret.SignatureWithPublicKeyV1{})

	// Get signed intent hash for notary signature
	signedIntentHash, err := signedIntent.Hash()
	if err != nil {
		return nil, fmt.Errorf("failed to get signed intent hash: %w", err)
	}

	// Sign with local ECDSA key
	retPrivKey, err := ret.NewPrivateKey(c.privKey.D.Bytes(), ret.CurveSecp256k1)
	if err != nil {
		return nil, fmt.Errorf("failed to create RET private key: %w", err)
	}
	signature := retPrivKey.SignToSignature(signedIntentHash.AsHash())

	// Create notarized transaction
	notarizedTransaction := ret.NewNotarizedTransactionV1(signedIntent, signature)

	// Compile to bytes
	notarizedTransactionBytes, err := notarizedTransaction.ToPayloadBytes()
	if err != nil {
		return nil, fmt.Errorf("failed to compile transaction: %w", err)
	}

	return notarizedTransactionBytes, nil
}

func (c *Client) getVaultAddress() (*ret.Address, error) {
	// Return cached vault address if available
	if c.vaultAddress != nil {
		return c.vaultAddress, nil
	}

	vaultPubKeyStr, err := mayanode.GetVaultPubKey()
	if err != nil {
		return nil, fmt.Errorf("failed to get vault pubkey: %w", err)
	}

	_, pubKeyBytes, err := bech32.DecodeAndConvert(vaultPubKeyStr)
	if err != nil {
		return nil, fmt.Errorf("failed to decode bech32 pubkey: %w", err)
	}

	// Skip first 5 bytes (amino encoding prefix) to get the raw 33-byte compressed secp256k1 key
	if len(pubKeyBytes) < 38 {
		return nil, fmt.Errorf("pubkey too short: %d bytes", len(pubKeyBytes))
	}
	rawPubKeyBytes := pubKeyBytes[5:]

	// Derive Radix virtual account address from pubkey
	retPubKey := ret.PublicKeySecp256k1{Value: rawPubKeyBytes}
	vaultAddr, err := ret.AddressPreallocatedAccountAddressFromPublicKey(retPubKey, c.network.Id)
	if err != nil {
		return nil, fmt.Errorf("failed to derive vault address: %w", err)
	}

	c.vaultAddress = vaultAddr
	return vaultAddr, nil
}

func (c *Client) GetRouterVaultBalance(vaultPubKey common.PubKey) (cosmos.Uint, error) {
	_, routerAddr, err := mayanode.GetInboundAddress(c.chain)
	if err != nil {
		return cosmos.ZeroUint(), fmt.Errorf("failed to get XRD router address: %w", err)
	}
	if routerAddr == nil || routerAddr.IsEmpty() {
		return cosmos.ZeroUint(), fmt.Errorf("router address is empty for chain %s", c.chain)
	}

	retDecimal, err := router.GetVaultBalanceInRouter(c.coreAPI, routerAddr.String(), vaultPubKey, c.xrdResourceAddr, c.network.Id)
	if err != nil {
		return cosmos.ZeroUint(), fmt.Errorf("failed to query router vault balance: %w", err)
	}

	subunits, err := decimal.NonNegativeDecimalToUintSubunits(retDecimal)
	if err != nil {
		return cosmos.ZeroUint(), fmt.Errorf("failed to convert router balance to subunits: %w", err)
	}
	return decimal.DecimalSubunitsToMayaRoundingDown(subunits), nil
}

func (c *Client) buildMayaRouterDepositManifest(resourceAddress, routerAddress string, amount *ret.Decimal, memo string) (*ret.TransactionManifestV1, error) {
	// Get sender's account address
	pubKeyBytes, err := c.pubKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get public key bytes: %w", err)
	}
	retPubKey := ret.PublicKeySecp256k1{Value: pubKeyBytes}
	senderAddress, err := ret.AddressPreallocatedAccountAddressFromPublicKey(retPubKey, c.network.Id)
	if err != nil {
		return nil, fmt.Errorf("failed to derive sender address: %w", err)
	}

	// Parse router and resource addresses
	routerAddressRet, err := ret.NewAddress(routerAddress)
	if err != nil {
		return nil, fmt.Errorf("failed to parse router address: %w", err)
	}
	resourceAddressRet, err := ret.NewAddress(resourceAddress)
	if err != nil {
		return nil, fmt.Errorf("failed to parse resource address: %w", err)
	}

	vaultAddress, err := c.getVaultAddress()
	if err != nil {
		return nil, fmt.Errorf("failed to get vault address: %w", err)
	}

	// Build manifest using ManifestBuilder with FaucetLockFee convenience method
	builder := ret.NewManifestV1Builder()

	// Use FaucetLockFee() convenience method - pay fees from faucet
	builder, err = builder.FaucetLockFee()
	if err != nil {
		return nil, fmt.Errorf("failed to add faucet lock_fee: %w", err)
	}

	// CALL_METHOD sender_account "withdraw" resource amount
	builder, err = builder.CallMethod(
		ret.ManifestBuilderAddressStatic{Value: senderAddress},
		"withdraw",
		[]ret.ManifestBuilderValue{
			ret.ManifestBuilderValueAddressValue{Value: ret.ManifestBuilderAddressStatic{Value: resourceAddressRet}},
			ret.ManifestBuilderValueDecimalValue{Value: amount},
		})
	if err != nil {
		return nil, fmt.Errorf("failed to add withdraw: %w", err)
	}

	// TAKE_ALL_FROM_WORKTOP into bucket
	bucket := ret.ManifestBuilderBucket{Name: "bucket"}
	builder, err = builder.TakeAllFromWorktop(resourceAddressRet, bucket)
	if err != nil {
		return nil, fmt.Errorf("failed to add take_all_from_worktop: %w", err)
	}

	// CALL_METHOD router "user_deposit" sender vault bucket memo
	builder, err = builder.CallMethod(
		ret.ManifestBuilderAddressStatic{Value: routerAddressRet},
		"user_deposit",
		[]ret.ManifestBuilderValue{
			ret.ManifestBuilderValueAddressValue{Value: ret.ManifestBuilderAddressStatic{Value: senderAddress}},
			ret.ManifestBuilderValueAddressValue{Value: ret.ManifestBuilderAddressStatic{Value: vaultAddress}},
			ret.ManifestBuilderValueBucketValue{Value: bucket},
			ret.ManifestBuilderValueStringValue{Value: memo},
		})
	if err != nil {
		return nil, fmt.Errorf("failed to add user_deposit: %w", err)
	}

	manifest := builder.Build(c.network.Id)
	return manifest, nil
}

func (c *Client) buildTransferManifest(resourceAddress, recipientAddress string, amount *ret.Decimal) (*ret.TransactionManifestV1, error) {
	// Get sender's account address
	pubKeyBytes, err := c.pubKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("failed to get public key bytes: %w", err)
	}
	retPubKey := ret.PublicKeySecp256k1{Value: pubKeyBytes}
	senderAddress, err := ret.AddressPreallocatedAccountAddressFromPublicKey(retPubKey, c.network.Id)
	if err != nil {
		return nil, fmt.Errorf("failed to derive sender address: %w", err)
	}

	// Parse addresses
	recipientAddressRet, err := ret.NewAddress(recipientAddress)
	if err != nil {
		return nil, fmt.Errorf("failed to parse recipient address: %w", err)
	}
	resourceAddressRet, err := ret.NewAddress(resourceAddress)
	if err != nil {
		return nil, fmt.Errorf("failed to parse resource address: %w", err)
	}

	// Build manifest for simple transfer
	builder := ret.NewManifestV1Builder()

	// Use FaucetLockFee() convenience method - pay fees from faucet
	builder, err = builder.FaucetLockFee()
	if err != nil {
		return nil, fmt.Errorf("failed to add faucet lock_fee: %w", err)
	}

	// CALL_METHOD sender_account "withdraw" resource amount
	builder, err = builder.CallMethod(
		ret.ManifestBuilderAddressStatic{Value: senderAddress},
		"withdraw",
		[]ret.ManifestBuilderValue{
			ret.ManifestBuilderValueAddressValue{Value: ret.ManifestBuilderAddressStatic{Value: resourceAddressRet}},
			ret.ManifestBuilderValueDecimalValue{Value: amount},
		})
	if err != nil {
		return nil, fmt.Errorf("failed to add withdraw: %w", err)
	}

	// TAKE_FROM_WORKTOP into bucket
	bucket := ret.ManifestBuilderBucket{Name: "bucket"}
	builder, err = builder.TakeFromWorktop(resourceAddressRet, amount, bucket)
	if err != nil {
		return nil, fmt.Errorf("failed to add take_from_worktop: %w", err)
	}

	// CALL_METHOD recipient_account "try_deposit_or_abort" bucket
	builder, err = builder.CallMethod(
		ret.ManifestBuilderAddressStatic{Value: recipientAddressRet},
		"try_deposit_or_abort",
		[]ret.ManifestBuilderValue{
			ret.ManifestBuilderValueBucketValue{Value: bucket},
			ret.ManifestBuilderValueEnumValue{Discriminator: 0}, // None for authorized depositor
		})
	if err != nil {
		return nil, fmt.Errorf("failed to add deposit: %w", err)
	}

	manifest := builder.Build(c.network.Id)
	return manifest, nil
}

func (c *Client) BroadcastTx(signed []byte) (string, error) {
	// Decompile transaction to get intent hash
	notarizedTransaction, err := ret.NotarizedTransactionV1FromPayloadBytes(signed)
	if err != nil {
		return "", fmt.Errorf("failed to decompile transaction: %w", err)
	}

	txId, err := notarizedTransaction.IntentHash()
	if err != nil {
		return "", fmt.Errorf("failed to get intent hash: %w", err)
	}

	// Submit to Radix node
	err = c.coreAPI.SubmitTransaction(signed)
	if err != nil {
		return "", fmt.Errorf("failed to submit transaction: %w", err)
	}

	// Get intent hash in both formats
	txIdHex := fmt.Sprintf("%x", txId.Bytes())
	intentHashString := txId.AsStr()

	// Wait for transaction to be committed (like smoke test)
	// Poll for up to 30 seconds (Radix localnet can be slow)
	maxWait := time.Now().Add(30 * time.Second)
	var lastErr error
	for time.Now().Before(maxWait) {
		status, err := c.coreAPI.GetTransactionStatus(intentHashString)
		if err == nil {
			// Check if committed successfully
			if strings.Contains(status, "CommittedSuccess") {
				// Transaction successfully committed, return hex format for Bifrost
				return txIdHex, nil
			}
			// Check if committed with failure
			if strings.Contains(status, "CommittedFailure") || strings.Contains(status, "Rejected") {
				return "", fmt.Errorf("transaction %s failed with status: %s", intentHashString, status)
			}
			// Otherwise it's pending, continue waiting
		} else {
			// Save the last error but continue polling (transaction might not be indexed yet)
			lastErr = err
		}
		// Wait a bit before checking again
		time.Sleep(1 * time.Second)
	}

	// Include the last error if we had one
	if lastErr != nil {
		return "", fmt.Errorf("transaction %s did not get committed successfully within 30 seconds (last error: %w)", intentHashString, lastErr)
	}
	return "", fmt.Errorf("transaction %s did not get committed successfully within 30 seconds", intentHashString)
}

////////////////////////////////////////////////////////////////////////////////////////
// GetHeight
////////////////////////////////////////////////////////////////////////////////////////

func (c *Client) GetHeight() (int64, error) {
	return c.coreAPI.GetCurrentStateVersion()
}
