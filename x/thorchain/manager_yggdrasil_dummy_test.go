package thorchain

import (
	cosmos "gitlab.com/mayachain/thornode/common/cosmos"
)

type DummyYggManager struct{}

func NewDummyYggManger() *DummyYggManager {
	return &DummyYggManager{}
}

func (DummyYggManager) Fund(ctx cosmos.Context, mgr Manager) error {
	return errKaboom
}
