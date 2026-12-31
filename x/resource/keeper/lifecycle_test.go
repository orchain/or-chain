package keeper_test

import (
	"testing"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	resourcekeeper "orchain/x/resource/keeper"
	"orchain/x/resource/types"
)

func TestActivationTimeoutAutomaticallyRefundsCreatedEscrowLease(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	created, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	setResourceFixtureBlockTime(f, created.ActivationDeadline)

	require.NoError(t, f.keeper.ProcessLeaseLifecycle(f.ctx))

	cancelled, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	require.Equal(t, types.LeaseStatusCancelled, cancelled.Status)
	require.Equal(t, types.TerminationReasonActivationTimeout, cancelled.TerminationReason)
	require.Equal(t, amount.ZeroUORCoin(), cancelled.PaidOutUor)
	require.Equal(t, testUOR("1000"), cancelled.RefundedUor)
	require.Equal(t, sdkmath.NewInt(5000), f.bankKeeper.balanceFor(f.addressCodec, t, data.lessee).AmountOf(amount.BaseDenom))
	require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))
}

func TestExpireEndedLeasesOnlyFinalizesStateAfterActivationPayment(t *testing.T) {
	f := initFixture(t)
	data := createEscrowLeaseForLifecycle(t, f)
	ms := resourcekeeper.NewMsgServerImpl(f.keeper)
	setResourceFixtureBlockTime(f, 200)
	_, err := ms.ActivateLease(f.ctx, &types.MsgActivateLease{
		Operator: testResourceOperator(t),
		LeaseId:  data.leaseID,
	})
	require.NoError(t, err)
	active, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	setResourceFixtureBlockTime(f, active.EndAt)

	require.NoError(t, f.keeper.ProcessLeaseLifecycle(f.ctx))

	expired, err := f.keeper.GetLeaseRecord(f.ctx, data.leaseID)
	require.NoError(t, err)
	require.Equal(t, types.LeaseStatusExpired, expired.Status)
	require.Equal(t, expired.TotalPriceUor, expired.PaidOutUor)
	require.Equal(t, amount.ZeroUORCoin(), expired.RefundedUor)
	require.Equal(t, sdkmath.NewInt(1000), f.bankKeeper.balanceFor(f.addressCodec, t, data.owner).AmountOf(amount.BaseDenom))
	require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))
	liability, err := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, amount.ZeroUORCoin(), liability)
}

func TestProcessLeaseLifecycleBoundsActivationTimeoutsPerBlock(t *testing.T) {
	f := initFixture(t)
	owner := testAddress(t, 71)
	lessee := testAddress(t, 72)
	const leaseCount = 101
	resource := validResourceListing(t, 1, 71, leaseCount, types.ResourceStatusLeased)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))

	for id := uint64(1); id <= leaseCount; id++ {
		lease := types.LeaseRecord{
			LeaseId:            id,
			ResourceId:         resource.ResourceId,
			Lessee:             lessee,
			Status:             types.LeaseStatusCreated,
			CreatedAt:          100,
			UpdatedAt:          100,
			Payee:              owner,
			BillingPeriod:      types.BillingPeriodMonth,
			PeriodCount:        1,
			UnitPriceUor:       testUOR("1000"),
			TotalPriceUor:      testUOR("1000"),
			PaidOutUor:         amount.ZeroUORCoin(),
			RefundedUor:        amount.ZeroUORCoin(),
			TermSeconds:        types.MonthTermSeconds,
			ActivationDeadline: 200,
		}
		require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
		require.NoError(t, f.keeper.LeaseActivationDeadlineQueue.Set(
			f.ctx,
			collections.Join(lease.ActivationDeadline, lease.LeaseId),
		))
	}
	totalEscrow := testUOR("101000")
	require.NoError(t, f.keeper.EscrowLiabilityUor.Set(f.ctx, totalEscrow))
	f.bankKeeper.moduleBalances[types.ModuleName] = sdk.NewCoins(totalEscrow)
	setResourceFixtureBlockTime(f, 200)

	require.NoError(t, f.keeper.ProcessLeaseLifecycle(f.ctx))
	var createdAfterFirst int
	for id := uint64(1); id <= leaseCount; id++ {
		lease, err := f.keeper.GetLeaseRecord(f.ctx, id)
		require.NoError(t, err)
		if lease.Status == types.LeaseStatusCreated {
			createdAfterFirst++
		}
	}
	// 第一块最多退款 100 条；第 101 条必须留给下一块，证明迭代不会无界扫描或转账。
	require.Equal(t, 1, createdAfterFirst)

	require.NoError(t, f.keeper.ProcessLeaseLifecycle(f.ctx))
	for id := uint64(1); id <= leaseCount; id++ {
		lease, err := f.keeper.GetLeaseRecord(f.ctx, id)
		require.NoError(t, err)
		require.Equal(t, types.LeaseStatusCancelled, lease.Status)
	}
	require.Equal(t, sdkmath.NewInt(101000), f.bankKeeper.balanceFor(f.addressCodec, t, lessee).AmountOf(amount.BaseDenom))
}
