package common

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/blang/semver"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/btcsuite/btcutil"
	"github.com/btcsuite/btcutil/bech32"
	eth "github.com/ethereum/go-ethereum/common"
	ret "github.com/radixdlt/radix-engine-toolkit-go/v2/radix_engine_toolkit_uniffi"
	"gitlab.com/mayachain/cardano-go"
	dashutil "gitlab.com/mayachain/dashd-go/btcutil"
	dashchaincfg "gitlab.com/mayachain/dashd-go/chaincfg"

	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"

	"gitlab.com/mayachain/mayanode/common/cosmos"
)

type Address string

const (
	NoAddress      = Address("")
	NoopAddress    = Address("noop")
	EVMNullAddress = Address("0x0000000000000000000000000000000000000000")

	// ZEC shielded address prefixes (include bech32 separator '1' for precision)
	// Sprout (deprecated legacy shielded pool) - uses base58, no separator
	zecSproutMainnetPrefix = "zc"
	zecSproutRegtestPrefix = "zt" // Also used for testnet

	// Sapling (current shielded pool) - bech32 format with '1' separator
	zecShieldedMainnetPrefix = "zs1"
	zecShieldedTestnetPrefix = "ztestsapling1"
	zecShieldedRegtestPrefix = "zregtestsapling1"

	// Note: Orchard (newest shielded pool) does not have standalone address prefixes.
	// Orchard only exists as a component within unified addresses (u1, utest, uregtest).
)

var addressRegexV111 = regexp.MustCompile("^[:_A-Za-z0-9]*$")

func NewAddress(address string, version semver.Version) (Address, error) {
	switch {
	case version.GTE(semver.MustParse("1.129.0")): // add cardano
		return NewAddressV129(address, version)
	case version.GTE(semver.MustParse("1.127.0")): // feat/tex-zec-new
		return NewAddressV127(address, version)
	case version.GTE(semver.MustParse("1.125.0")): // fix-zec-shielded-validation
		return NewAddressV125(address)
	case version.GTE(semver.MustParse("1.124.0")): // zec-shielded
		return NewAddressV124(address)
	case version.GTE(semver.MustParse("1.120.0")): // zcash
		return NewAddressV120(address)
	case version.GTE(semver.MustParse("1.111.0")):
		return NewAddressV111(address)
	default:
		return NewAddressV1(address)
	}
}

// NewAddressV129 create a new Address with Cardano address support
func NewAddressV129(address string, version semver.Version) (Address, error) {
	if len(address) == 0 {
		return NoAddress, nil
	}

	if !addressRegexV111.MatchString(address) {
		return NoAddress, fmt.Errorf("address format not supported: %s", address)
	}

	// Reject Sprout addresses permanently as the pool is deprecated and unsupported.
	lowerAddr := strings.ToLower(address)
	if strings.HasPrefix(lowerAddr, zecSproutMainnetPrefix) ||
		strings.HasPrefix(lowerAddr, zecSproutRegtestPrefix) {
		return NoAddress, errors.New("zcash sprout addresses are not supported")
	}

	// Check is eth address
	if eth.IsHexAddress(address) {
		return Address(address), nil
	}

	hrp, _, err := bech32.Decode(address)
	if err == nil {
		isZECUnified := hrp == "u" || hrp == "utest" || hrp == "uregtest"
		if !isZECUnified {
			return Address(address), nil
		}
	}

	_, err = btcutil.DecodeAddress(address, &chaincfg.MainNetParams)
	if err == nil {
		return Address(address), nil
	}

	_, err = btcutil.DecodeAddress(address, &chaincfg.TestNet3Params)
	if err == nil {
		return Address(address), nil
	}

	_, err = dashutil.DecodeAddress(address, &dashchaincfg.MainNetParams)
	if err == nil {
		return Address(address), nil
	}

	_, err = dashutil.DecodeAddress(address, &dashchaincfg.TestNet3Params)
	if err == nil {
		return Address(address), nil
	}

	_, err = dashutil.DecodeAddress(address, &dashchaincfg.RegressionNetParams)
	if err == nil {
		return Address(address), nil
	}

	processedAddr := tryUnabbreviateAddress(address, XRDChain)
	_, err = ret.NewAddress(processedAddr)
	if err == nil {
		return Address(processedAddr), nil
	}

	if isValidZcashAddress(address, version) {
		return Address(address), nil
	}

	lowerAddr = strings.ToLower(address)
	if strings.HasPrefix(lowerAddr, "u1") ||
		strings.HasPrefix(lowerAddr, "utest1") ||
		strings.HasPrefix(lowerAddr, "uregtest1") ||
		strings.HasPrefix(lowerAddr, "t1") ||
		strings.HasPrefix(lowerAddr, "t3") ||
		strings.HasPrefix(lowerAddr, "tm") ||
		strings.HasPrefix(lowerAddr, "tn") ||
		strings.HasPrefix(lowerAddr, "tex") {
		var network zec.Network
		switch CurrentChainNetwork {
		case TestNet:
			network = zec.NetworkTest
		case MockNet:
			network = zec.NetworkRegtest
		default:
			network = zec.NetworkMain
		}
		err = zec.ValidateAddress(address, network, version)
		return NoAddress, fmt.Errorf("address format not supported: %s, err: %w", address, err)
	}

	// Check ADA address formats
	_, err = cardano.DecodeAddress(address, cardano.NetworkMainNet)
	if err == nil {
		return Address(address), nil
	}

	_, err = cardano.DecodeAddress(address, cardano.NetworkPreProd)
	if err == nil {
		return Address(address), nil
	}

	_, err = cardano.DecodeAddress(address, cardano.NetworkPrivateNet)
	if err == nil {
		return Address(address), nil
	}

	return NoAddress, errors.New("address format not supported")
}

// NewAddressV127 create a new Address with ZEC TEX address support
func NewAddressV127(address string, version semver.Version) (Address, error) {
	if len(address) == 0 {
		return NoAddress, nil
	}

	if !addressRegexV111.MatchString(address) {
		return NoAddress, fmt.Errorf("address format not supported: %s", address)
	}

	// Reject Sprout addresses permanently as the pool is deprecated and unsupported.
	lowerAddr := strings.ToLower(address)
	if strings.HasPrefix(lowerAddr, zecSproutMainnetPrefix) ||
		strings.HasPrefix(lowerAddr, zecSproutRegtestPrefix) {
		return NoAddress, errors.New("zcash sprout addresses are not supported")
	}

	// Check is eth address
	if eth.IsHexAddress(address) {
		return Address(address), nil
	}

	// Check bech32 addresses for other chains (e.g. MAYA, THOR, BNB, ATOM, BTC segwit)
	//
	// IMPORTANT: Valid ZEC unified addresses NEVER enter this block!
	// They use bech32m encoding, so bech32.Decode always fails on them (checksum mismatch).
	// They skip this entire section and go directly to ZEC Rust validation below.
	//
	// This section only handles:
	// 1. Non-ZEC bech32 addresses (MAYA, THOR, BNB, ATOM, BTC segwit) - accepted
	// 2. Malformed addresses with unified HRPs but wrong encoding - rejected by Rust validation
	hrp, _, err := bech32.Decode(address)
	if err == nil {
		// Successfully decoded as bech32 (not bech32m)
		// Check if it's a malformed address with unified HRP but wrong encoding
		// (HRP is already normalized to lowercase by bech32.Decode per BIP-173)
		isZECUnified := hrp == "u" || hrp == "utest" || hrp == "uregtest"
		if !isZECUnified {
			// Non-ZEC bech32 address (MAYA, THOR, BNB, ATOM, etc.) - accept it
			return Address(address), nil
		}
		// Malformed address: has unified HRP but uses bech32 instead of bech32m
		// Continue to ZEC Rust validation which will reject it
	}

	// Check other BTC address formats with mainnet
	_, err = btcutil.DecodeAddress(address, &chaincfg.MainNetParams)
	if err == nil {
		return Address(address), nil
	}

	// Check BTC address formats with testnet
	_, err = btcutil.DecodeAddress(address, &chaincfg.TestNet3Params)
	if err == nil {
		return Address(address), nil
	}

	// Check DASH address formats with mainnet
	_, err = dashutil.DecodeAddress(address, &dashchaincfg.MainNetParams)
	if err == nil {
		return Address(address), nil
	}

	// Check DASH address formats with testnet
	_, err = dashutil.DecodeAddress(address, &dashchaincfg.TestNet3Params)
	if err == nil {
		return Address(address), nil
	}

	// Check DASH address formats with mocknet
	_, err = dashutil.DecodeAddress(address, &dashchaincfg.RegressionNetParams)
	if err == nil {
		return Address(address), nil
	}

	// Check XRD address formats including abbreviated one
	processedAddr := tryUnabbreviateAddress(address, XRDChain)
	_, err = ret.NewAddress(processedAddr)
	if err == nil {
		return Address(processedAddr), nil
	}

	// ZEC address validation using the Rust library (handles bech32m for unified addresses
	// and pure Sapling/Orchard receivers). Any valid ZEC address (transparent, shielded, or TEX)
	// should be accepted here.
	if isValidZcashAddress(address, version) {
		return Address(address), nil
	}

	// If it looks like a ZEC address but is invalid, return the validation error from Rust
	lowerAddr = strings.ToLower(address)
	if strings.HasPrefix(lowerAddr, "u1") ||
		strings.HasPrefix(lowerAddr, "utest1") ||
		strings.HasPrefix(lowerAddr, "uregtest1") ||
		strings.HasPrefix(lowerAddr, "t1") ||
		strings.HasPrefix(lowerAddr, "t3") ||
		strings.HasPrefix(lowerAddr, "tm") ||
		strings.HasPrefix(lowerAddr, "tn") || // testnet/regtest P2SH
		strings.HasPrefix(lowerAddr, "tex") {
		// Return the validation error from Rust
		var network zec.Network
		switch CurrentChainNetwork {
		case TestNet:
			network = zec.NetworkTest
		case MockNet:
			network = zec.NetworkRegtest
		default: // common.MainNet, common.StageNet
			network = zec.NetworkMain
		}
		err = zec.ValidateAddress(address, network, version)
		return NoAddress, fmt.Errorf("address format not supported: %s, err: %w", address, err)
	}

	// Not a valid address for any of the chains
	return NoAddress, errors.New("address format not supported")
}

// tryUnabbreviateAddress try to unabbreviate the address with specific rule
func tryUnabbreviateAddress(addr string, chain Chain) string {
	if chain == XRDChain {
		// unabbreviate into an account address, but only if this isn't already a valid address
		if _, err := ret.NewAddress(addr); err != nil {
			addrWithoutPrefix := addr
			match := false
			for _, nextPrefix := range RadixPrefixAbbreviations {
				addrWithoutPrefix, match = strings.CutPrefix(addr, nextPrefix)
				if match {
					break
				}
			}
			return RadixAccountAddressPrefix + addrWithoutPrefix
		}
	}

	return addr
}

func (addr Address) IsChain(chain Chain, version semver.Version) bool {
	switch {
	case version.GTE(semver.MustParse("1.129.0")): // add cardano
		return addr.IsChainV129(chain, version)
	case version.GTE(semver.MustParse("1.127.0")): // feat/tex-zec-new
		return addr.IsChainV127(chain, version)
	case version.GTE(semver.MustParse("1.125.0")): // fix-zec-shielded-validation
		return addr.IsChainV125(chain, version)
	case version.GTE(semver.MustParse("1.124.0")): // zec-shielded
		return addr.IsChainV124(chain)
	case version.GTE(semver.MustParse("1.120.0")): // zcash
		return addr.IsChainV120(chain)
	case version.GTE(semver.MustParse("1.112.0")):
		return addr.IsChainV112(chain)
	case version.GTE(semver.MustParse("1.111.0")):
		return addr.IsChainV111(chain)
	case version.GTE(semver.MustParse("1.108.0")):
		return addr.IsChainV108(chain)
	default:
		return addr.IsChainV107(chain)
	}
}

func (addr Address) IsChainV129(chain Chain, version semver.Version) bool {
	if addr.String() == "" {
		return false
	}

	if chain.IsEVM() {
		return strings.HasPrefix(addr.String(), "0x")
	}
	switch chain {
	case BNBChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "bnb" || prefix == "tbnb"
	case AZTECChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "aztec" || prefix == "taztec" || prefix == "saztec"
	case BASEChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "maya" || prefix == "tmaya" || prefix == "smaya"
	case THORChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "thor" || prefix == "tthor"
	case KUJIChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "kujira"
	case BTCChain:
		prefix, _, err := bech32.Decode(addr.String())
		if err == nil && (prefix == "bc" || prefix == "tb") {
			return true
		}
		_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.MainNetParams)
		if err == nil {
			return true
		}
		_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.TestNet3Params)
		if err == nil {
			return true
		}
		return false
	case DASHChain:
		_, err := dashutil.DecodeAddress(addr.String(), &dashchaincfg.MainNetParams)
		if err == nil {
			return true
		}
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.TestNet3Params)
		if err == nil {
			return true
		}
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.RegressionNetParams)
		if err == nil {
			return true
		}
		return false
	case XRDChain:
		_, err := ret.NewAddress(addr.String())
		return err == nil
	case ZECChain:
		return addr.isValidZcashAddress(version)
	case ADAChain:
		_, err := cardano.DecodeAddress(addr.String(), cardano.NetworkMainNet)
		if err == nil {
			return true
		}
		_, err = cardano.DecodeAddress(addr.String(), cardano.NetworkPreProd)
		if err == nil {
			return true
		}
		_, err = cardano.DecodeAddress(addr.String(), cardano.NetworkPrivateNet)
		if err == nil {
			return true
		}
		return false
	default:
		return true
	}
}

func (addr Address) IsChainV127(chain Chain, version semver.Version) bool {
	if addr.String() == "" {
		return false
	}

	if chain.IsEVM() {
		return strings.HasPrefix(addr.String(), "0x")
	}
	switch chain {
	case BNBChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "bnb" || prefix == "tbnb"
	case AZTECChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "aztec" || prefix == "taztec" || prefix == "saztec"
	case BASEChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "maya" || prefix == "tmaya" || prefix == "smaya"
	case THORChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "thor" || prefix == "tthor"
	case KUJIChain:
		prefix, _, _ := bech32.Decode(addr.String())
		return prefix == "kujira"
	case BTCChain:
		prefix, _, err := bech32.Decode(addr.String())
		if err == nil && (prefix == "bc" || prefix == "tb") {
			return true
		}
		// Check mainnet other formats
		_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.MainNetParams)
		if err == nil {
			return true
		}
		// Check testnet other formats
		_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.TestNet3Params)
		if err == nil {
			return true
		}
		return false
	case DASHChain:
		// Check mainnet other formats
		_, err := dashutil.DecodeAddress(addr.String(), &dashchaincfg.MainNetParams)
		if err == nil {
			return true
		}
		// Check testnet other formats
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.TestNet3Params)
		if err == nil {
			return true
		}
		// Check mocknet / regression other formats
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.RegressionNetParams)
		if err == nil {
			return true
		}
		return false
	case XRDChain:
		_, err := ret.NewAddress(addr.String())
		return err == nil
	case ZECChain:
		return addr.isValidZcashAddress(version)
	default:
		return true // if THORNode don't specifically check a chain yet, assume its ok.
	}
}

func (addr Address) GetChain(version semver.Version) Chain {
	switch {
	case version.GTE(semver.MustParse("1.129.0")): // add cardano
		return addr.getChainV129(version)
	case version.GTE(semver.MustParse("1.120.0")): // zcash
		return addr.getChainV120(version)
	case version.GTE(semver.MustParse("1.112.0")):
		return addr.getChainV112(version)
	case version.GTE(semver.MustParse("1.109.0")):
		return addr.getChainV109(version)
	case version.GTE(semver.MustParse("1.107.0")):
		return addr.getChainV107(version)
	default:
		return addr.getChainV105(version)
	}
}

func (addr Address) getChainV129(version semver.Version) Chain {
	for _, chain := range []Chain{ETHChain, BNBChain, BASEChain, BTCChain, DASHChain, THORChain, KUJIChain, AVAXChain, ARBChain, XRDChain, ZECChain, ADAChain} {
		if addr.IsChain(chain, version) {
			return chain
		}
	}
	return EmptyChain
}

func (addr Address) getChainV120(version semver.Version) Chain {
	for _, chain := range []Chain{ETHChain, BNBChain, BASEChain, BTCChain, DASHChain, THORChain, KUJIChain, AVAXChain, ARBChain, XRDChain, ZECChain} {
		if addr.IsChain(chain, version) {
			return chain
		}
	}
	return EmptyChain
}

func (addr Address) GetNetwork(version semver.Version, chain Chain) ChainNetwork {
	switch {
	case version.GTE(semver.MustParse("1.129.0")): // add cardano
		return addr.getNetworkV129(chain)
	case version.GTE(semver.MustParse("1.127.0")): // feat/tex-zec-new
		return addr.getNetworkV127(chain)
	case version.GTE(semver.MustParse("1.120.0")): // zcash
		return addr.getNetworkV120(chain)
	case version.GTE(semver.MustParse("1.111.0")):
		return addr.getNetworkV111(chain)
	default:
		return addr.getNetworkV1(version, chain)
	}
}

func (addr Address) getNetworkV129(chain Chain) ChainNetwork {
	mainNetPredicate := func() ChainNetwork {
		if CurrentChainNetwork == StageNet {
			return StageNet
		}
		return MainNet
	}
	if addr == NoAddress {
		return mainNetPredicate()
	}
	// EVM addresses don't have different prefixes per network
	if chain.IsEVM() {
		return CurrentChainNetwork
	}
	switch chain {
	case BNBChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "bnb") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tbnb") {
			return TestNet
		}
	case AZTECChain:
		return CurrentChainNetwork
	case BASEChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "maya") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tmaya") {
			return TestNet
		}
		if strings.EqualFold(prefix, "smaya") {
			return StageNet
		}
	case KUJIChain:
		return CurrentChainNetwork
	case THORChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "thor") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tthor") {
			return TestNet
		}
	case BTCChain:
		prefix, _, _ := bech32.Decode(addr.String())
		switch prefix {
		case "bc":
			return mainNetPredicate()
		case "tb":
			return TestNet
		case "bcrt":
			return MockNet
		default:
			_, err := btcutil.DecodeAddress(addr.String(), &chaincfg.MainNetParams)
			if err == nil {
				return mainNetPredicate()
			}
			_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.TestNet3Params)
			if err == nil {
				return TestNet
			}
			_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.RegressionNetParams)
			if err == nil {
				return MockNet
			}
		}
	case DASHChain:
		_, err := dashutil.DecodeAddress(addr.String(), &dashchaincfg.MainNetParams)
		if err == nil {
			return mainNetPredicate()
		}
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.TestNet3Params)
		if err == nil {
			return TestNet
		}
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.RegressionNetParams)
		if err == nil {
			return MockNet
		}
	case XRDChain:
		retAddr, err := ret.NewAddress(addr.String())
		if err != nil {
			return mainNetPredicate()
		}
		switch retAddr.NetworkId() {
		case 1:
			return mainNetPredicate()
		case 2:
			return StageNet
		case 34:
			return TestNet
		case 240:
			return MockNet
		default:
			return mainNetPredicate()
		}
	case ZECChain:
		if zec.ValidateAddressV127(addr.String(), zec.NetworkMain) == nil {
			return mainNetPredicate()
		}
		if zec.ValidateAddressV127(addr.String(), zec.NetworkRegtest) == nil {
			return MockNet
		}
		if zec.ValidateAddressV127(addr.String(), zec.NetworkTest) == nil {
			return TestNet
		}
	case ADAChain:
		_, err := cardano.DecodeAddress(addr.String(), cardano.NetworkMainNet)
		if err == nil {
			return mainNetPredicate()
		}
		_, err = cardano.DecodeAddress(addr.String(), cardano.NetworkPreProd)
		if err == nil {
			return TestNet
		}
		_, err = cardano.DecodeAddress(addr.String(), cardano.NetworkPrivateNet)
		if err == nil {
			return MockNet
		}
	}
	return CurrentChainNetwork
}

func (addr Address) getNetworkV127(chain Chain) ChainNetwork {
	mainNetPredicate := func() ChainNetwork {
		if CurrentChainNetwork == StageNet {
			return StageNet
		}
		return MainNet
	}
	if addr == NoAddress {
		return mainNetPredicate()
	}
	// EVM addresses don't have different prefixes per network
	if chain.IsEVM() {
		return CurrentChainNetwork
	}
	switch chain {
	case BNBChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "bnb") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tbnb") {
			return TestNet
		}
	case AZTECChain:
		return CurrentChainNetwork
	case BASEChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "maya") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tmaya") {
			return TestNet
		}
		if strings.EqualFold(prefix, "smaya") {
			return StageNet
		}
	case KUJIChain:
		return CurrentChainNetwork
	case THORChain:
		prefix, _, _ := bech32.Decode(addr.String())
		if strings.EqualFold(prefix, "thor") {
			return mainNetPredicate()
		}
		if strings.EqualFold(prefix, "tthor") {
			return TestNet
		}
	case BTCChain:
		prefix, _, _ := bech32.Decode(addr.String())
		switch prefix {
		case "bc":
			return mainNetPredicate()
		case "tb":
			return TestNet
		case "bcrt":
			return MockNet
		default:
			_, err := btcutil.DecodeAddress(addr.String(), &chaincfg.MainNetParams)
			if err == nil {
				return mainNetPredicate()
			}
			_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.TestNet3Params)
			if err == nil {
				return TestNet
			}
			_, err = btcutil.DecodeAddress(addr.String(), &chaincfg.RegressionNetParams)
			if err == nil {
				return MockNet
			}
		}
	case DASHChain:
		// Check mainnet other formats
		_, err := dashutil.DecodeAddress(addr.String(), &dashchaincfg.MainNetParams)
		if err == nil {
			return mainNetPredicate()
		}
		// Check testnet other formats
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.TestNet3Params)
		if err == nil {
			return TestNet
		}
		// Check mocknet / regression other formats
		_, err = dashutil.DecodeAddress(addr.String(), &dashchaincfg.RegressionNetParams)
		if err == nil {
			return MockNet
		}
	case XRDChain:
		retAddr, err := ret.NewAddress(addr.String())
		if err != nil {
			return mainNetPredicate()
		}
		switch retAddr.NetworkId() {
		case 1:
			return mainNetPredicate()
		case 2:
			return StageNet
		case 34:
			return TestNet
		case 240:
			return MockNet
		default:
			return mainNetPredicate()
		}
	case ZECChain:
		if zec.ValidateAddressV127(addr.String(), zec.NetworkMain) == nil { // feat/tex-zec-new
			return mainNetPredicate()
		}
		if zec.ValidateAddressV127(addr.String(), zec.NetworkRegtest) == nil {
			return MockNet
		}
		if zec.ValidateAddressV127(addr.String(), zec.NetworkTest) == nil {
			return TestNet
		}
	}
	return CurrentChainNetwork
}

func (addr Address) AccAddress() (cosmos.AccAddress, error) {
	return cosmos.AccAddressFromBech32(addr.String())
}

func (addr Address) Equals(addr2 Address) bool {
	return strings.EqualFold(addr.String(), addr2.String())
}

func (addr Address) IsEmpty() bool {
	return strings.TrimSpace(addr.String()) == ""
}

func (addr Address) IsNoop() bool {
	return addr.Equals(NoopAddress)
}

func (addr Address) String() string {
	return string(addr)
}

func (addr Address) AbbreviatedString(version semver.Version) string {
	if addr.GetChain(version) == XRDChain {
		abbreviatedAddr, _ := strings.CutPrefix(addr.String(), RadixAccountAddressPrefix)
		return abbreviatedAddr
	}

	return addr.String()
}

func (addr Address) isValidZcashAddress(version semver.Version) bool {
	return isValidZcashAddress(addr.String(), version)
}

func isValidZcashAddress(address string, version semver.Version) bool {
	if strings.TrimSpace(address) == "" {
		return false
	}
	for _, network := range []zec.Network{zec.NetworkMain, zec.NetworkRegtest, zec.NetworkTest} {
		if zec.ValidateAddress(address, network, version) == nil {
			return true
		}
	}
	return false
}

// IsOrHasTransparentZcashAddress checks if the Zcash address has transparent component
func (addr Address) IsOrHasTransparentZcashAddress(version semver.Version) bool {
	// Check mainnet
	if zec.IsOrHasValidTransparentAddress(addr.String(), zec.NetworkMain, version) {
		return true
	}
	// Check regtest
	if zec.IsOrHasValidTransparentAddress(addr.String(), zec.NetworkRegtest, version) {
		return true
	}
	return false
}

// IsShieldedZcashAddress checks if the address is a shielded Zcash address (Sapling or Orchard)
func (addr Address) IsShieldedZcashAddress() bool {
	// Check mainnet
	if valid, err := zec.ValidateShieldedSource(addr.String(), zec.NetworkMain); err == nil && valid {
		return true
	}
	// Check regtest
	if valid, err := zec.ValidateShieldedSource(addr.String(), zec.NetworkRegtest); err == nil && valid {
		return true
	}
	return false
}

func (addr Address) IsShieldedSourceMarkerAddress() bool {
	var shieldedSourceMarkerAddress string
	switch CurrentChainNetwork {
	case MockNet, TestNet:
		shieldedSourceMarkerAddress = zec.RegtestNetParams.ShieldedSourceMarkerAddress
	default: // common.MainNet, common.StageNet
		shieldedSourceMarkerAddress = zec.MainNetParams.ShieldedSourceMarkerAddress
	}
	return addr.String() == shieldedSourceMarkerAddress
}

// NormalizeZcashAddressForOutbound mirrors the Rust builder's receiver selection so
// address comparisons during outbound matching use the same canonical form that the
// transaction builder will actually emit on-chain.
//
// Selection logic:
// - TEX -> convert to transparent
// - Transparent -> keep transparent
// - Unified -> prefer Orchard, then Sapling, then Transparent
// - Sapling/Orchard -> keep as-is
// If no component can be derived (invalid/unknown), returns the original address.
func (addr Address) NormalizeZcashAddressForOutbound() Address {
	s := addr.String()
	if s == "" {
		return addr
	}

	// Prefer the Rust FFI (exact parity with builder); will require UniFFI regen.
	var net zec.Network
	switch CurrentChainNetwork {
	case MockNet:
		net = zec.NetworkRegtest
	case TestNet:
		net = zec.NetworkTest
	default:
		net = zec.NetworkMain
	}
	if normalized, err := zec.NormalizeAddressForOutbound(s, net); err == nil && normalized != "" {
		return Address(normalized)
	}
	return addr
}
