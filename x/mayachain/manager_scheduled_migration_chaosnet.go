//go:build !testnet && !stagenet && !regtest && !mocknet
// +build !testnet,!stagenet,!regtest,!mocknet

package mayachain

import "gitlab.com/mayachain/mayanode/common/cosmos"

// processMigration is the chaosnet (mainnet) implementation. It is empty by
// default — populate it inside the release that ships the migration, then
// flip the `ScheduledMigration` Mimir to schedule execution.
func (m *ScheduledMigrationMgr) processMigration(_ cosmos.Context, _ Manager) error {
	return nil
}
