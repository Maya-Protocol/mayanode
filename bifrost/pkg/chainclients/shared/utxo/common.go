package utxo

import (
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"gitlab.com/mayachain/mayanode/bifrost/mayaclient"
	"gitlab.com/mayachain/mayanode/common"
)

// AsgardCache holds cached asgard addresses with fetch timestamp for atomic operations
type AsgardCache struct {
	Addresses []common.Address
	FetchedAt time.Time
}

func GetAsgardAddresses(chain common.Chain, bridge mayaclient.MayachainBridge) ([]common.Address, error) {
	vaults, err := bridge.GetAsgardPubKeys()
	if err != nil {
		return nil, fmt.Errorf("fail to get asgards : %w", err)
	}

	newAddresses := make([]common.Address, 0)
	useEddsa := chain.GetSigningAlgo() == common.SigningAlgoEd25519
	for _, v := range vaults {
		pk := v.PubKey
		if useEddsa {
			if v.EddsaPubKey.IsEmpty() {
				// Skip vaults without ed25519 pubkeys for ed25519 chains.
				log.Warn().
					Str("chain", chain.String()).
					Str("vault", v.PubKey.String()).
					Msg("vault missing PubKeyEddsa, skipping address derivation")
				continue
			}
			pk = v.EddsaPubKey
		}

		var addr common.Address
		addr, err = pk.GetAddress(chain)
		if err != nil {
			log.Err(err).
				Str("chain", chain.String()).
				Str("pubkey", pk.String()).
				Msg("fail to derive asgard address")
			continue
		}
		newAddresses = append(newAddresses, addr)
	}
	return newAddresses, nil
}
