//go:build stagenet
// +build stagenet

package mayachain

import "gitlab.com/mayachain/mayanode/common/cosmos"

// processMigration is the stagenet body executed once when the
// `ScheduledMigration` Mimir-controlled height is reached. Same logic as
// chaosnet so the team can dress-rehearse the KUJI/XRD residual cleanup on
// stagenet before arming chaosnet.
//
// IMPORTANT: clear this body back to `return nil` in the next release.
func (m *ScheduledMigrationMgr) processMigration(ctx cosmos.Context, mgr Manager) error {
	mgrs, ok := mgr.(*Mgrs)
	if !ok {
		ctx.Logger().Error("scheduled migration kuji/xrd: manager is not *Mgrs; skipping")
		return nil
	}
	removeKujiXrdDecommissionedState(ctx, mgrs)
	return nil
}
