//go:build regtest
// +build regtest

package mayachain

import "gitlab.com/mayachain/mayanode/common/cosmos"

// scheduledMigrationTestSentinelKey is the Mimir key set by the regtest /
// mocknet `processMigration` so regression suites and unit tests can assert
// the dispatcher fired exactly once at the configured height. Mirrored in
// the mocknet build of this file so `make test` (which runs under -tags=mocknet)
// observes the same key.
const scheduledMigrationTestSentinelKey = "SCHEDULED-MIGRATION-SENTINEL"

// scheduledMigrationTestSentinelValue is the value written under the sentinel key.
const scheduledMigrationTestSentinelValue int64 = 123

// processMigration sets a sentinel Mimir value used by the
// `scheduled-migration` regression suite to detect that the dispatcher fired.
func (m *ScheduledMigrationMgr) processMigration(ctx cosmos.Context, mgr Manager) error {
	mgr.Keeper().SetMimir(ctx, scheduledMigrationTestSentinelKey, scheduledMigrationTestSentinelValue)
	return nil
}
