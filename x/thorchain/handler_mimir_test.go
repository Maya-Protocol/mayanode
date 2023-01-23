package thorchain

import (
	"strings"

	. "gopkg.in/check.v1"

	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
)

type HandlerMimirSuite struct{}

var _ = Suite(&HandlerMimirSuite{})

func (s *HandlerMimirSuite) SetUpSuite(c *C) {
	SetupConfigForTest()
}

func (s *HandlerMimirSuite) TestValidate(c *C) {
	ctx, keeper := setupKeeperForTest(c)

	addr, _ := cosmos.AccAddressFromBech32(ADMINS[0])
	handler := NewMimirHandler(NewDummyMgrWithKeeper(keeper))
	// happy path
	msg := NewMsgMimir("foo", 44, addr)
	err := handler.validate(ctx, *msg)
	c.Assert(err, IsNil)

	// invalid msg
	msg = &MsgMimir{}
	err = handler.validate(ctx, *msg)
	c.Assert(err, NotNil)
}

func (s *HandlerMimirSuite) TestHandle(c *C) {
	ctx, keeper := setupKeeperForTest(c)

	handler := NewMimirHandler(NewDummyMgrWithKeeper(keeper))

	addr, err := cosmos.AccAddressFromBech32(ADMINS[0])
	c.Assert(err, IsNil)
	msg := NewMsgMimir("foo", 55, addr)
	sdkErr := handler.handle(ctx, *msg)
	c.Assert(sdkErr, IsNil)
	val, err := keeper.GetMimir(ctx, "foo")
	c.Assert(err, IsNil)
	c.Check(val, Equals, int64(55))

	invalidMsg := NewMsgNetworkFee(ctx.BlockHeight(), common.BNBChain, 1, bnbSingleTxFee.Uint64(), GetRandomBech32Addr())
	result, err := handler.Run(ctx, invalidMsg)
	c.Check(err, NotNil)
	c.Check(result, IsNil)

	msg.Signer = GetRandomBech32Addr()
	result, err = handler.Run(ctx, msg)
	c.Assert(err, NotNil)
	c.Assert(result, IsNil)

	msg1 := NewMsgMimir("hello", 1, addr)
	result, err = handler.Run(ctx, msg1)
	c.Check(err, IsNil)
	c.Check(result, NotNil)

	val, err = keeper.GetMimir(ctx, "hello")
	c.Assert(err, IsNil)
	c.Assert(val, Equals, int64(1))

	// delete mimir
	msg1 = NewMsgMimir("hello", -3, addr)
	result, err = handler.Run(ctx, msg1)
	c.Check(err, IsNil)
	c.Check(result, NotNil)
	val, err = keeper.GetMimir(ctx, "hello")
	c.Assert(err, IsNil)
	c.Assert(val, Equals, int64(-1))

	// Test IBC mimir params
	IBCReceiveEnabled := strings.ToUpper("IBCReceiveEnabled")
	IBCSendEnabled := strings.ToUpper("IBCSendEnabled")

	msg = NewMsgMimir(IBCReceiveEnabled, 1, addr)
	sdkErr = handler.handle(ctx, *msg)
	val, err = keeper.GetMimir(ctx, IBCReceiveEnabled)
	c.Assert(sdkErr, IsNil)
	c.Assert(err, IsNil)
	c.Check(val, Equals, int64(1))

	msg = NewMsgMimir(IBCSendEnabled, 1, addr)
	sdkErr = handler.handle(ctx, *msg)
	val, err = keeper.GetMimir(ctx, IBCSendEnabled)
	c.Assert(sdkErr, IsNil)
	c.Assert(err, IsNil)
	c.Check(val, Equals, int64(1))

	params := keeper.GetIBCTransferParams(ctx)
	c.Check(params.ReceiveEnabled, Equals, true)
	c.Check(params.SendEnabled, Equals, true)

	msg = NewMsgMimir(IBCReceiveEnabled, 0, addr)
	sdkErr = handler.handle(ctx, *msg)
	val, err = keeper.GetMimir(ctx, IBCReceiveEnabled)
	c.Assert(sdkErr, IsNil)
	c.Assert(err, IsNil)
	c.Check(val, Equals, int64(0))

	msg = NewMsgMimir(IBCSendEnabled, 0, addr)
	sdkErr = handler.handle(ctx, *msg)
	val, err = keeper.GetMimir(ctx, IBCSendEnabled)
	c.Assert(sdkErr, IsNil)
	c.Assert(err, IsNil)
	c.Check(val, Equals, int64(0))

	params = keeper.GetIBCTransferParams(ctx)
	c.Check(params.ReceiveEnabled, Equals, false)
	c.Check(params.SendEnabled, Equals, false)

}
