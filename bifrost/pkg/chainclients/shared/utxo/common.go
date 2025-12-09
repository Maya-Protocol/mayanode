package utxo

import (
	"fmt"
	"time"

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
	for _, v := range vaults {
		var addr common.Address
		addr, err = v.PubKey.GetAddress(chain)
		if err != nil {
			continue
		}
		newAddresses = append(newAddresses, addr)
	}
	return newAddresses, nil
}
