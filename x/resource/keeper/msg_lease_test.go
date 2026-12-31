package keeper_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
)

// setResourceFixtureBlockTime 把测试上下文推进到确定的共识 Unix 秒，不读取墙钟。
func setResourceFixtureBlockTime(f *fixture, unix int64) {
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(unix, 0))
}

// escrowLeaseFixture 保存专用消息用例共同使用的租约与参与方。
type escrowLeaseFixture struct {
	leaseID uint64
	owner   string
	lessee  string
}

// createEscrowLeaseForLifecycle 在 100 秒创建一条总价 1000uor 的单月托管租约。
func createEscrowLeaseForLifecycle(t *testing.T, f *fixture) escrowLeaseFixture {
	t.Helper()
	setResourceFixtureBlockTime(f, 100)
	owner := testAddress(t, 61)
	lessee := testAddress(t, 62)
	resource := validResourceListing(t, 1, 61, 1, types.ResourceStatusAvailable)
	resource.MonthlyPriceUor = testUOR("1000")
	resource.YearlyPriceUor = testUOR("10000")
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	f.bankKeeper.setSpendable(f.addressCodec, t, lessee, sdk.NewCoins(testUOR("5000")))

	resp, err := keeper.NewMsgServerImpl(f.keeper).CreateLease(f.ctx, &types.MsgCreateLease{
		Creator:       lessee,
		ResourceId:    resource.ResourceId,
		Lessee:        lessee,
		BillingPeriod: types.BillingPeriodMonth,
		PeriodCount:   1,
	})
	require.NoError(t, err)
	return escrowLeaseFixture{leaseID: resp.LeaseId, owner: owner, lessee: lessee}
}

func TestActivateLeasePaysFullTotalToSnapshotPayee(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	before := f.bankKeeper.balanceFor(f.addressCodec, t, data.owner)
	setResourceFixtureBlockTime(f, 200)

	response, err := keeper.NewMsgServerImpl(f.keeper).ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	})
	require.NoError(t, err)
	require.Equal(t, testUOR("1000"), response.PaidOutUor)
	require.Equal(t, data.owner, response.Payee)
	after := f.bankKeeper.balanceFor(f.addressCodec, t, data.owner)
	require.Equal(
		t,
		sdkmath.NewInt(1000),
		after.AmountOf(amount.BaseDenom).Sub(before.AmountOf(amount.BaseDenom)),
	)

	lease, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	require.Equal(t, types.LeaseStatusActive, lease.Status)
	require.True(t, lease.PaidOutUor.Equal(lease.TotalPriceUor))
	require.True(t, lease.RefundedUor.IsZero())
	liability, err := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.NoError(t, err)
	require.True(t, liability.IsZero())
}

func TestActivateLeasePayoutFailureRollsBackState(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	f.bankKeeper.moduleToAccountErr = errors.New("injected payout failure")
	setResourceFixtureBlockTime(f, 200)

	_, err := keeper.NewMsgServerImpl(f.keeper).ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	})
	require.ErrorContains(t, err, "injected payout failure")

	lease, getErr := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, getErr)
	require.Equal(t, types.LeaseStatusCreated, lease.Status)
	require.True(t, lease.PaidOutUor.IsZero())
	liability, getErr := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.NoError(t, getErr)
	require.True(t, liability.Equal(lease.TotalPriceUor))
}

func TestActivateLeaseCannotPayTwice(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	setResourceFixtureBlockTime(f, 200)
	message := &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	}

	_, err := keeper.NewMsgServerImpl(f.keeper).ActivateLease(f.ctx, message)
	require.NoError(t, err)
	afterFirst := f.bankKeeper.balanceFor(f.addressCodec, t, data.owner)

	_, err = keeper.NewMsgServerImpl(f.keeper).ActivateLease(f.ctx, message)
	require.Error(t, err)
	require.True(t, types.ErrInvalidState.Is(err))
	require.Equal(t, afterFirst, f.bankKeeper.balanceFor(f.addressCodec, t, data.owner))
}

func TestMsgServer_ActivateLeaseUsesBlockTimeAndMovesLifecycleIndexes(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testAddress(t, 63),
		LeaseId:  data.leaseID,
	})
	require.Error(t, err)
	require.True(t, types.ErrUnauthorized.Is(err))

	created, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	setResourceFixtureBlockTime(f, created.ActivationDeadline)
	_, err = ms.ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	})
	require.ErrorContains(t, err, "deadline")

	setResourceFixtureBlockTime(f, 200)
	beforeModule := f.bankKeeper.moduleBalanceFor(types.ModuleName)
	resp, err := ms.ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	})
	require.NoError(t, err)
	require.Equal(t, int64(200), resp.StartAt)
	require.Equal(t, int64(200)+types.MonthTermSeconds, resp.EndAt)
	require.Equal(t, sdk.NewCoins(testUOR("1000")), beforeModule)
	require.Empty(t, f.bankKeeper.moduleBalanceFor(types.ModuleName))
	require.Equal(t, data.owner, resp.Payee)
	require.Equal(t, testUOR("1000"), resp.PaidOutUor)

	active, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	require.Equal(t, types.LeaseStatusActive, active.Status)
	require.Equal(t, testResourceOperator(t), active.Operator)
	require.Equal(t, resp.StartAt, active.StartAt)
	require.Equal(t, resp.EndAt, active.EndAt)

	hasActivation, err := f.keeper.LeaseActivationDeadlineQueue.Has(
		f.ctx,
		collections.Join(created.ActivationDeadline, created.LeaseId),
	)
	require.NoError(t, err)
	require.False(t, hasActivation)
	hasExpiry, err := f.keeper.LeaseExpiryQueue.Has(f.ctx, collections.Join(active.EndAt, active.LeaseId))
	require.NoError(t, err)
	require.True(t, hasExpiry)
}

func TestMsgServer_CancelLeaseRefundsCreatedLeaseExactlyOnce(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	ms := keeper.NewMsgServerImpl(f.keeper)

	// Lease.lessee 只拥有退款权益，不能自行触发退款；
	// 默认 Resource Operator 必须先确认服务器尚未交付，才能执行链上取消。
	_, err := ms.CancelLease(f.ctx, &types.MsgCancelLease{
		Creator: data.lessee,
		LeaseId: data.leaseID,
	})
	require.Error(t, err)
	require.True(t, types.ErrUnauthorized.Is(err))

	_, err = ms.CancelLease(f.ctx, &types.MsgCancelLease{
		Creator: testAddress(t, 64),
		LeaseId: data.leaseID,
	})
	require.Error(t, err)
	require.True(t, types.ErrUnauthorized.Is(err))

	resp, err := ms.CancelLease(f.ctx, &types.MsgCancelLease{
		Creator: testResourceOperator(t),
		LeaseId: data.leaseID,
	})
	require.NoError(t, err)
	require.Equal(t, testUOR("1000"), resp.RefundedUor)
	require.Equal(t, sdkmath.NewInt(5000), f.bankKeeper.balanceFor(f.addressCodec, t, data.lessee).AmountOf(amount.BaseDenom))
	require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))

	lease, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	require.Equal(t, types.LeaseStatusCancelled, lease.Status)
	require.Equal(t, types.TerminationReasonLesseeCancelled, lease.TerminationReason)
	require.Equal(t, testResourceOperator(t), lease.Operator)
	require.Equal(t, data.lessee, lease.Lessee)
	require.Equal(t, amount.ZeroUORCoin(), lease.PaidOutUor)
	require.Equal(t, testUOR("1000"), lease.RefundedUor)
	liability, err := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, amount.ZeroUORCoin(), liability)
	resource, err := f.keeper.GetResourceListing(f.ctx, lease.ResourceId)
	require.NoError(t, err)
	require.Equal(t, types.ResourceStatusAvailable, resource.Status)

	_, err = ms.CancelLease(f.ctx, &types.MsgCancelLease{
		Creator: testResourceOperator(t),
		LeaseId: data.leaseID,
	})
	require.Error(t, err)
	require.Equal(t, sdkmath.NewInt(5000), f.bankKeeper.balanceFor(f.addressCodec, t, data.lessee).AmountOf(amount.BaseDenom))
}

func TestMsgServer_TerminateLeaseEnforcesReasonMatrixAndSettlesActiveFault(t *testing.T) {
	t.Run("created only accepts activation_failed", func(t *testing.T) {
		f := initFixture(t)
		data := createEscrowLeaseForLifecycle(t, f)
		ms := keeper.NewMsgServerImpl(f.keeper)

		_, err := ms.TerminateLease(f.ctx, &types.MsgTerminateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
			Reason:   types.TerminationReasonProviderFault,
		})
		require.Error(t, err)

		resp, err := ms.TerminateLease(f.ctx, &types.MsgTerminateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
			Reason:   types.TerminationReasonActivationFailed,
		})
		require.NoError(t, err)
		require.Equal(t, amount.ZeroUORCoin(), resp.PaidOutUor)
		require.Equal(t, testUOR("1000"), resp.RefundedUor)
	})

	t.Run("active provider fault records termination without refund", func(t *testing.T) {
		f := initFixture(t)
		data := createEscrowLeaseForLifecycle(t, f)
		ms := keeper.NewMsgServerImpl(f.keeper)
		setResourceFixtureBlockTime(f, 200)
		_, err := ms.ActivateLease(f.ctx, &types.MsgActivateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
		})
		require.NoError(t, err)

		setResourceFixtureBlockTime(f, 200+types.MonthTermSeconds/2)
		resp, err := ms.TerminateLease(f.ctx, &types.MsgTerminateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
			Reason:   types.TerminationReasonProviderFault,
		})
		require.NoError(t, err)
		require.Equal(t, testUOR("1000"), resp.PaidOutUor)
		require.Equal(t, amount.ZeroUORCoin(), resp.RefundedUor)

		lease, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
		require.NoError(t, err)
		require.Equal(t, types.LeaseStatusCancelled, lease.Status)
		require.Equal(t, int64(200)+types.MonthTermSeconds/2, lease.TerminatedAt)
		require.Equal(t, testUOR("1000"), lease.PaidOutUor)
		require.Equal(t, amount.ZeroUORCoin(), lease.RefundedUor)
		require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))
		require.Equal(t, sdkmath.NewInt(1000), f.bankKeeper.balanceFor(f.addressCodec, t, data.owner).AmountOf(amount.BaseDenom))
	})

	t.Run("already ended active cannot manufacture refund", func(t *testing.T) {
		f := initFixture(t)
		data := createEscrowLeaseForLifecycle(t, f)
		ms := keeper.NewMsgServerImpl(f.keeper)
		setResourceFixtureBlockTime(f, 200)
		_, err := ms.ActivateLease(f.ctx, &types.MsgActivateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
		})
		require.NoError(t, err)
		setResourceFixtureBlockTime(f, 200+types.MonthTermSeconds)

		_, err = ms.TerminateLease(f.ctx, &types.MsgTerminateLease{
			Operator: testResourceOperator(t),
			LeaseId:  data.leaseID,
			Reason:   types.TerminationReasonPlatformEmergency,
		})
		require.ErrorContains(t, err, "expired")
	})
}

func TestMsgServer_CancelLeaseBankFailureDoesNotMutateLeaseOrLiability(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	ms := keeper.NewMsgServerImpl(f.keeper)
	f.bankKeeper.moduleToAccountErr = fmt.Errorf("refund rejected")

	_, err := ms.CancelLease(f.ctx, &types.MsgCancelLease{
		Creator: testResourceOperator(t),
		LeaseId: data.leaseID,
	})
	require.ErrorContains(t, err, "refund rejected")
	lease, getErr := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, getErr)
	require.Equal(t, types.LeaseStatusCreated, lease.Status)
	liability, getErr := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.NoError(t, getErr)
	require.Equal(t, testUOR("1000"), liability)
	require.Equal(t, sdkmath.NewInt(1000), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))
}
