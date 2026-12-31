package keeper

import (
	"bytes"
	"testing"
	"time"

	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"orchain/x/ortokenomics/types"
)

func TestMsgUpdateParamsRequiresAdminAndSynchronizesStaking(t *testing.T) {
	f := newRewardFixture(t)
	admin, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{1}, 20))
	require.NoError(t, err)
	attacker, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{2}, 20))
	require.NoError(t, err)
	require.NoError(t, f.keeper.Admin.Set(f.ctx, admin))
	server := NewMsgServerImpl(f.keeper)

	params := types.DefaultParams()
	params.MaxValidators = 1_500
	// 模拟从旧的 1 秒 / 20% 参数在线切换，不能只验证默认值自洽。
	previous := params
	previous.UnbondingSeconds = 1
	previous.CommissionDefault = "0.200000000000000000"
	require.NoError(t, f.keeper.Params.Set(f.ctx, previous))
	require.NoError(t, f.keeper.syncStakingParams(f.ctx, previous))
	params.UnbondingSeconds = 86_400
	params.CommissionDefault = "0.300000000000000000"
	_, err = server.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: attacker, Params: params})
	require.ErrorContains(t, err, "admin")
	unchanged, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, previous, unchanged)
	require.Equal(t, time.Second, f.staking.params.UnbondingTime)

	_, err = server.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: admin, Params: params})
	require.NoError(t, err)
	stored, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, uint32(1_500), stored.MaxValidators)
	require.Equal(t, uint32(1_500), f.staking.params.MaxValidators)
	require.Equal(t, params, stored)
	require.Equal(t, 24*time.Hour, f.staking.params.UnbondingTime)
	require.Equal(t, "0.100000000000000000", f.staking.params.MinCommissionRate.String())
}

func TestMsgAdminControlsSlashingAndSoftwareUpgrade(t *testing.T) {
	f := newRewardFixture(t)
	admin, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{1}, 20))
	require.NoError(t, err)
	require.NoError(t, f.keeper.Admin.Set(f.ctx, admin))
	server := NewMsgServerImpl(f.keeper)

	_, err = server.UpdateSlashingParams(f.ctx, &types.MsgUpdateSlashingParams{
		Authority: admin, SignedBlocksWindow: 20_000, MinSignedPerWindow: "0.95",
		DowntimeJailSeconds: 600, SlashFractionDoubleSign: "0.05", SlashFractionDowntime: "0.0001",
	})
	require.NoError(t, err)
	require.Equal(t, int64(20_000), f.slashing.params.SignedBlocksWindow)
	require.Equal(t, 10*time.Minute, f.slashing.params.DowntimeJailDuration)

	plan := upgradetypes.Plan{Name: "tokenomics-v2", Height: 1_000, Info: "validator installs new binary manually"}
	_, err = server.ScheduleUpgrade(f.ctx.WithBlockHeight(100), &types.MsgScheduleUpgrade{
		Authority: admin, Name: plan.Name, Height: plan.Height, Info: plan.Info,
	})
	require.NoError(t, err)
	require.Equal(t, plan, f.upgrade.plan)
	_, err = server.CancelUpgrade(f.ctx, &types.MsgCancelUpgrade{Authority: admin})
	require.NoError(t, err)
	require.True(t, f.upgrade.cleared)
}

func TestMsgAdminTransferIsTwoStep(t *testing.T) {
	f := newRewardFixture(t)
	current, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{1}, 20))
	require.NoError(t, err)
	next, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{2}, 20))
	require.NoError(t, err)
	outsider, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{3}, 20))
	require.NoError(t, err)
	require.NoError(t, f.keeper.Admin.Set(f.ctx, current))
	server := NewMsgServerImpl(f.keeper)

	_, err = server.ProposeAdmin(f.ctx, &types.MsgProposeAdmin{Authority: current, PendingAdmin: next})
	require.NoError(t, err)
	_, err = server.AcceptAdmin(f.ctx, &types.MsgAcceptAdmin{PendingAdmin: outsider})
	require.ErrorContains(t, err, "pending admin")
	_, err = server.AcceptAdmin(f.ctx, &types.MsgAcceptAdmin{PendingAdmin: next})
	require.NoError(t, err)

	stored, err := f.keeper.Admin.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, next, stored)
	pending, err := f.keeper.PendingAdmin.Get(f.ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
	_, err = server.ProposeAdmin(f.ctx, &types.MsgProposeAdmin{Authority: current, PendingAdmin: outsider})
	require.ErrorContains(t, err, "admin")
}

func TestMsgSetRewardPausedResetsRewardCursor(t *testing.T) {
	f := newRewardFixture(t)
	admin, err := f.keeper.addressCodec.BytesToString(bytes.Repeat([]byte{1}, 20))
	require.NoError(t, err)
	require.NoError(t, f.keeper.Admin.Set(f.ctx, admin))
	server := NewMsgServerImpl(f.keeper)

	_, err = server.SetRewardPaused(f.ctx, &types.MsgSetRewardPaused{Authority: admin, Paused: true})
	require.NoError(t, err)
	params, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.True(t, params.Paused)
	state, err := f.keeper.RewardState.Get(f.ctx)
	require.NoError(t, err)
	require.Zero(t, state.LastRewardTimeUnixNano)
}
