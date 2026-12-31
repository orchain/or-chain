package keeper

import (
	"bytes"
	"errors"
	"testing"

	"cosmossdk.io/collections"
	"cosmossdk.io/math"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"orchain/x/ortokenomics/types"
)

func TestScheduledExitRequiresOwnerAndExecutesOnceAtHeight(t *testing.T) {
	f := newRewardFixture(t)
	ownerBytes := bytes.Repeat([]byte{4}, 20)
	owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(10)

	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: 12})
	require.NoError(t, err)
	has, err := f.keeper.ScheduledExitQueue.Has(ctx, collections.Join(int64(12), validator))
	require.NoError(t, err)
	require.True(t, has)

	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(11)))
	require.True(t, f.staking.undelegated.IsNil() || f.staking.undelegated.IsZero())
	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(12)))
	require.Equal(t, "100.000000000000000000", f.staking.undelegated.String())
	has, err = f.keeper.ScheduledExitQueue.Has(ctx, collections.Join(int64(12), validator))
	require.NoError(t, err)
	require.False(t, has)

	// 相同高度重复调用不会再次触发 Undelegate。
	f.staking.undelegated = math.LegacyZeroDec()
	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(12)))
	require.True(t, f.staking.undelegated.IsZero())
}

func TestScheduledExitRejectsNonOwnerAndAllowsCancel(t *testing.T) {
	f := newRewardFixture(t)
	ownerBytes := bytes.Repeat([]byte{5}, 20)
	owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	other, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{6}, 20))
	require.NoError(t, err)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(20)

	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: other, ValidatorAddress: validator, ExitHeight: 22})
	require.ErrorContains(t, err, "owner")
	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: 22})
	require.NoError(t, err)
	_, err = server.CancelScheduledExit(ctx, &types.MsgCancelScheduledExit{Owner: owner, ValidatorAddress: validator})
	require.NoError(t, err)
	_, err = f.keeper.ScheduledExits.Get(ctx, validator)
	require.Error(t, err)
}

func TestScheduledExitTreatsMissingDelegationAsCompleted(t *testing.T) {
	f := newRewardFixture(t)
	ownerBytes := bytes.Repeat([]byte{7}, 20)
	owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(30)

	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: 32})
	require.NoError(t, err)
	// Owner 可以在预约到期前通过标准 Staking 消息先完成退出；到期处理必须幂等清理，不能把
	// ErrNoDelegation 返回给 EndBlock 并让所有验证者都无法提交该高度。
	f.staking.delegationErr = stakingtypes.ErrNoDelegation
	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(32)))

	has, err := f.keeper.ScheduledExitQueue.Has(ctx, collections.Join(int64(32), validator))
	require.NoError(t, err)
	require.False(t, has)
	_, err = f.keeper.ScheduledExits.Get(ctx, validator)
	require.Error(t, err)
}

func TestScheduledExitRetriesUserStateErrorAtNextAvailableHeight(t *testing.T) {
	f := newRewardFixture(t)
	ownerBytes := bytes.Repeat([]byte{8}, 20)
	owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(40)

	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: 42})
	require.NoError(t, err)
	// Cosmos SDK 在待解质押记录达到上限时会拒绝新的 Undelegate。这是单个用户能够制造的
	// 暂时状态，系统应确定性延后预约，而不是让错误逃逸到共识层。
	f.staking.undelegateErr = errors.New("maximum unbonding delegation entries reached")
	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(42)))

	hasOld, err := f.keeper.ScheduledExitQueue.Has(ctx, collections.Join(int64(42), validator))
	require.NoError(t, err)
	require.False(t, hasOld)
	hasRetry, err := f.keeper.ScheduledExitQueue.Has(ctx, collections.Join(int64(43), validator))
	require.NoError(t, err)
	require.True(t, hasRetry)
	exit, err := f.keeper.ScheduledExits.Get(ctx, validator)
	require.NoError(t, err)
	require.Equal(t, int64(43), exit.ExitHeight)
	events := ctx.EventManager().Events()
	require.NotEmpty(t, events)
	retryEvent := events[len(events)-1]
	require.Equal(t, "ortokenomics_exit_retry_scheduled", retryEvent.Type)
	require.Equal(t, "43", retryEvent.Attributes[2].Value, "重试事件必须公布真正写入队列的新高度")

	f.staking.undelegateErr = nil
	require.NoError(t, f.keeper.ProcessScheduledExits(ctx.WithBlockHeight(43)))
	require.Equal(t, "100.000000000000000000", f.staking.undelegated.String())
}

func TestScheduledExitLimitsReservationsPerHeight(t *testing.T) {
	f := newRewardFixture(t)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(50)
	const (
		exitHeight                    int64 = 52
		expectedReservationsPerHeight       = 100
	)

	for index := 0; index < expectedReservationsPerHeight; index++ {
		ownerBytes := bytes.Repeat([]byte{byte(index + 1)}, 20)
		owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
		require.NoError(t, err)
		validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
		require.NoError(t, err)
		_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: exitHeight})
		require.NoError(t, err)
	}

	overflowBytes := bytes.Repeat([]byte{byte(expectedReservationsPerHeight + 1)}, 20)
	overflowOwner, err := f.keeper.addressCodec.BytesToString(overflowBytes)
	require.NoError(t, err)
	overflowValidator, err := f.staking.validatorCodec.BytesToString(overflowBytes)
	require.NoError(t, err)
	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: overflowOwner, ValidatorAddress: overflowValidator, ExitHeight: exitHeight})
	require.ErrorContains(t, err, "capacity")
}

func TestScheduledExitCannotBeCancelledAtTargetHeight(t *testing.T) {
	f := newRewardFixture(t)
	ownerBytes := bytes.Repeat([]byte{110}, 20)
	owner, err := f.keeper.addressCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	validator, err := f.staking.validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	server := NewMsgServerImpl(f.keeper)
	ctx := f.ctx.WithBlockHeight(60)

	_, err = server.ScheduleExit(ctx, &types.MsgScheduleExit{Owner: owner, ValidatorAddress: validator, ExitHeight: 62})
	require.NoError(t, err)
	_, err = server.CancelScheduledExit(ctx.WithBlockHeight(62), &types.MsgCancelScheduledExit{Owner: owner, ValidatorAddress: validator})
	require.ErrorContains(t, err, "already due")
}
