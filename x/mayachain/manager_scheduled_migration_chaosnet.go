//go:build !testnet && !stagenet && !regtest && !mocknet
// +build !testnet,!stagenet,!regtest,!mocknet

package mayachain

import "gitlab.com/mayachain/mayanode/common/cosmos"

// processMigration is the chaosnet (mainnet) body executed once when the
// `ScheduledMigration` Mimir-controlled height is reached.
//
// In this release the body removes residual KUJI / XRD asset balances on
// every Active and Retiring asgard and drops any pending KUJI / XRD entries
// from the TxOut store. The KUJI and XRD bifrost daemons have been
// decommissioned, so the residuals can no longer be migrated or refunded
// on-chain — writing them off lets the retiring vault complete its lifecycle
// without the migration scheduler queuing outbounds against funds that can
// no longer be signed.
//
// IMPORTANT: per the release-discipline noted on `ScheduledMigrationMgr`,
// the next release MUST clear this body back to `return nil` so that any
// future operator who arms the `ScheduledMigration` Mimir cannot replay
// this migration.
func (m *ScheduledMigrationMgr) processMigration(ctx cosmos.Context, mgr Manager) error {
	mgrs, ok := mgr.(*Mgrs)
	if !ok {
		ctx.Logger().Error("scheduled migration kuji/xrd: manager is not *Mgrs; skipping")
		return nil
	}
	removeKujiXrdDecommissionedState(ctx, mgrs)
	return nil
}
