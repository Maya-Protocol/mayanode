//go:build testnet || (mocknet && !regtest)
// +build testnet mocknet,!regtest

package mayachain

import "gitlab.com/mayachain/mayanode/common/cosmos"

// scheduledMigrationTestSentinelKey is the Mimir key set by the mocknet /
// regtest `processMigration` so unit tests and regression suites can assert
// the dispatcher fired exactly once. Mirrored in the regtest build of this
// file (the `make test` target builds with -tags=mocknet, so unit tests see
// this constant).
const scheduledMigrationTestSentinelKey = "SCHEDULED-MIGRATION-SENTINEL"

// scheduledMigrationTestSentinelValue is the value written under the sentinel key.
const scheduledMigrationTestSentinelValue int64 = 123

// processMigration sets a sentinel Mimir value so unit tests can assert the
// dispatcher fired. On mocknet replays operators may swap this body to
// exercise the real migration ahead of chaosnet rollout.
func (m *ScheduledMigrationMgr) processMigration(ctx cosmos.Context, mgr Manager) error {
	mgr.Keeper().SetMimir(ctx, scheduledMigrationTestSentinelKey, scheduledMigrationTestSentinelValue)
	return nil
}
