package keeper_test

import (
	"fmt"
	"testing"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/internal/platform"
	registrytypes "orchain/x/registry/types"
	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

// validMonthlyYearlyRegisterMessage 构造新版 Resource 双价格挂牌消息。
func validMonthlyYearlyRegisterMessage(t *testing.T, owner string) *types.MsgRegisterResource {
	t.Helper()
	return &types.MsgRegisterResource{
		Creator:         owner,
		Name:            "H100 Server",
		Region:          "ap-southeast",
		SpecSummary:     "H100 80G x 1",
		MonthlyPriceUor: testUOR("100"),
		YearlyPriceUor:  testUOR("1000"),
		CapacitySlots:   2,
		PayoutAddress:   owner,
	}
}

func TestRegisterResourceStoresIndependentPayoutAddress(t *testing.T) {
	f := initFixture(t)
	payout := testAddress(t, 70)
	msg := validMonthlyYearlyRegisterMessage(t, testResourceOperator(t))
	msg.PayoutAddress = payout

	response, err := keeper.NewMsgServerImpl(f.keeper).RegisterResource(f.ctx, msg)
	require.NoError(t, err)

	resource, err := f.keeper.GetResourceListing(f.ctx, response.ResourceId)
	require.NoError(t, err)
	// Resource 管理权仍属于官方 Operator，独立收款钱包只接收租金，不能获得任何状态写权限。
	require.Equal(t, testResourceOperator(t), resource.Owner)
	require.Equal(t, payout, resource.PayoutAddress)
}

func TestRegisterResourceRejectsInvalidPayout(t *testing.T) {
	f := initFixture(t)
	encode := func(raw []byte) string {
		address, err := f.addressCodec.BytesToString(raw)
		require.NoError(t, err)
		return address
	}

	tests := []struct {
		name    string
		address string
	}{
		{name: "empty", address: ""},
		{name: "zero", address: encode(make([]byte, 20))},
		{name: "registry precompile", address: encode(platform.RegistryPrecompileAddress.Bytes())},
		{name: "run precompile", address: encode(platform.RunPrecompileAddress.Bytes())},
		{name: "resource precompile", address: encode(platform.ResourcePrecompileAddress.Bytes())},
		{name: "registry module", address: encode(authtypes.NewModuleAddress(registrytypes.ModuleName))},
		{name: "run module", address: encode(authtypes.NewModuleAddress(runtypes.ModuleName))},
		{name: "resource module", address: encode(authtypes.NewModuleAddress(types.ModuleName))},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			msg := validMonthlyYearlyRegisterMessage(t, testResourceOperator(t))
			msg.PayoutAddress = test.address

			_, err := keeper.NewMsgServerImpl(f.keeper).RegisterResource(f.ctx, msg)
			require.Error(t, err)
			require.True(t, types.ErrInvalidRequest.Is(err))
		})
	}
}

func TestCreateLeaseSnapshotsPayoutAddress(t *testing.T) {
	f := initFixture(t)
	lessee := testAddress(t, 71)
	payout := testAddress(t, 72)
	resource := validResourceListing(t, 1, 61, 1, types.ResourceStatusAvailable)
	resource.PayoutAddress = payout
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	f.bankKeeper.setSpendable(
		f.addressCodec,
		t,
		lessee,
		sdk.NewCoins(testUOR("5000000000000000000")),
	)

	response, err := keeper.NewMsgServerImpl(f.keeper).CreateLease(f.ctx, &types.MsgCreateLease{
		Creator: lessee, ResourceId: resource.ResourceId, Lessee: lessee,
		BillingPeriod: types.BillingPeriodMonth, PeriodCount: 1,
	})
	require.NoError(t, err)

	lease, err := f.keeper.GetLeaseRecord(f.ctx, response.LeaseId)
	require.NoError(t, err)
	require.Equal(t, payout, lease.Payee)
	require.True(t, lease.PaidOutUor.IsZero())
}

func TestUpdateResourcePayoutDoesNotRewriteExistingLeasePayee(t *testing.T) {
	f := initFixture(t)
	lessee := testAddress(t, 73)
	payoutA := testAddress(t, 74)
	payoutB := testAddress(t, 75)
	resource := validResourceListing(t, 1, 61, 1, types.ResourceStatusAvailable)
	resource.Owner = testResourceOperator(t)
	resource.PayoutAddress = payoutA
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	f.bankKeeper.setSpendable(
		f.addressCodec,
		t,
		lessee,
		sdk.NewCoins(testUOR("5000000000000000000")),
	)

	created, err := keeper.NewMsgServerImpl(f.keeper).CreateLease(f.ctx, &types.MsgCreateLease{
		Creator: lessee, ResourceId: resource.ResourceId, Lessee: lessee,
		BillingPeriod: types.BillingPeriodMonth, PeriodCount: 1,
	})
	require.NoError(t, err)

	resource.PayoutAddress = payoutB
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	lease, err := f.keeper.GetLeaseRecord(f.ctx, created.LeaseId)
	require.NoError(t, err)
	// 历史 Lease 必须始终向创建时的钱包付款，Resource 后续换钱包不能追溯改写已托管资金的归属。
	require.Equal(t, payoutA, lease.Payee)
}

func TestMsgServer_ResourceCatalogIsManagedOnlyByDefaultResourceOperator(t *testing.T) {
	t.Run("ordinary account cannot register resource", func(t *testing.T) {
		f := initFixture(t)
		ms := keeper.NewMsgServerImpl(f.keeper)
		ordinaryAccount := testAddress(t, 40)

		_, err := ms.RegisterResource(f.ctx, validMonthlyYearlyRegisterMessage(t, ordinaryAccount))

		require.Error(t, err)
		require.True(t, types.ErrUnauthorized.Is(err))
		// 未授权交易必须在分配 ID 和写入挂牌前失败，避免攻击者消耗官方目录主键或留下半成品状态。
		nextResourceID, nextErr := f.keeper.NextResourceID.Get(f.ctx)
		require.NoError(t, nextErr)
		require.Equal(t, uint64(1), nextResourceID)
		hasResource, hasErr := f.keeper.ResourceListings.Has(f.ctx, 1)
		require.NoError(t, hasErr)
		require.False(t, hasResource)
	})

	t.Run("default operator can register and becomes owner", func(t *testing.T) {
		f := initFixture(t)
		ms := keeper.NewMsgServerImpl(f.keeper)

		response, err := ms.RegisterResource(
			f.ctx,
			validMonthlyYearlyRegisterMessage(t, testResourceOperator(t)),
		)

		require.NoError(t, err)
		resource, getErr := f.keeper.GetResourceListing(f.ctx, response.ResourceId)
		require.NoError(t, getErr)
		require.Equal(t, testResourceOperator(t), resource.Owner)
		require.Equal(t, types.ResourceStatusAvailable, resource.Status)
	})

	t.Run("only default operator can update official resource", func(t *testing.T) {
		f := initFixture(t)
		ms := keeper.NewMsgServerImpl(f.keeper)
		resource := validResourceListing(t, 1, 2, 2, types.ResourceStatusAvailable)
		resource.Owner = testResourceOperator(t)
		require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))

		update := &types.MsgUpdateResource{
			Creator:         testAddress(t, 41),
			ResourceId:      resource.ResourceId,
			Name:            "Official H100 Updated",
			Region:          resource.Region,
			SpecSummary:     resource.SpecSummary,
			MonthlyPriceUor: resource.MonthlyPriceUor,
			YearlyPriceUor:  resource.YearlyPriceUor,
			PayoutAddress:   resource.PayoutAddress,
			Status:          types.ResourceStatusAvailable,
			CapacitySlots:   resource.CapacitySlots,
		}
		_, err := ms.UpdateResource(f.ctx, update)
		require.Error(t, err)
		require.True(t, types.ErrUnauthorized.Is(err))

		// 同一条消息只替换签名主体即可由官方 Operator 成功执行，证明权限来自链上 Params 而不是前端隐藏。
		update.Creator = testResourceOperator(t)
		_, err = ms.UpdateResource(f.ctx, update)
		require.NoError(t, err)
		updated, getErr := f.keeper.GetResourceListing(f.ctx, resource.ResourceId)
		require.NoError(t, getErr)
		require.Equal(t, update.Name, updated.Name)
	})
}

func TestMsgServer_RegisterResourceValidatesMonthlyAndYearlyPrices(t *testing.T) {
	// 价格校验测试必须使用有挂牌权限的官方 Operator，避免未授权错误抢先掩盖真正要验证的金额错误。
	owner := testResourceOperator(t)

	for _, tc := range []struct {
		name   string
		mutate func(*types.MsgRegisterResource)
	}{
		{
			name: "monthly wrong denom",
			mutate: func(msg *types.MsgRegisterResource) {
				msg.MonthlyPriceUor = sdk.NewInt64Coin("uatom", 100)
			},
		},
		{
			name: "yearly zero",
			mutate: func(msg *types.MsgRegisterResource) {
				msg.YearlyPriceUor = amount.ZeroUORCoin()
			},
		},
		{
			name: "yearly exceeds twelve months",
			mutate: func(msg *types.MsgRegisterResource) {
				msg.YearlyPriceUor = testUOR("1201")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			msg := validMonthlyYearlyRegisterMessage(t, owner)
			tc.mutate(msg)

			_, err := keeper.NewMsgServerImpl(f.keeper).RegisterResource(f.ctx, msg)
			require.Error(t, err)
			require.True(t, types.ErrInvalidAmount.Is(err))
		})
	}

	t.Run("yearly equal to twelve months is allowed", func(t *testing.T) {
		f := initFixture(t)
		msg := validMonthlyYearlyRegisterMessage(t, owner)
		msg.YearlyPriceUor = testUOR("1200")

		resp, err := keeper.NewMsgServerImpl(f.keeper).RegisterResource(f.ctx, msg)
		require.NoError(t, err)
		resource, err := f.keeper.GetResourceListing(f.ctx, resp.ResourceId)
		require.NoError(t, err)
		require.Equal(t, msg.MonthlyPriceUor, resource.MonthlyPriceUor)
		require.Equal(t, msg.YearlyPriceUor, resource.YearlyPriceUor)
	})
}

func TestMsgServer_CreateLeaseEscrowsFixedPackageWithoutPayingOwner(t *testing.T) {
	for _, tc := range []struct {
		name          string
		billingPeriod string
		periodCount   uint32
		wantUnit      string
		wantTotal     string
		wantTerm      int64
	}{
		{
			name:          "two monthly periods",
			billingPeriod: types.BillingPeriodMonth,
			periodCount:   2,
			wantUnit:      "100",
			wantTotal:     "200",
			wantTerm:      2 * types.MonthTermSeconds,
		},
		{
			name:          "three yearly periods",
			billingPeriod: types.BillingPeriodYear,
			periodCount:   3,
			wantUnit:      "1000",
			wantTotal:     "3000",
			wantTerm:      3 * types.YearTermSeconds,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			owner := testAddress(t, 42)
			lessee := testAddress(t, 43)
			resource := validResourceListing(t, 1, 42, 2, types.ResourceStatusAvailable)
			resource.MonthlyPriceUor = testUOR("100")
			resource.YearlyPriceUor = testUOR("1000")
			require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
			f.bankKeeper.setSpendable(f.addressCodec, t, lessee, sdk.NewCoins(testUOR("10000")))

			resp, err := ms.CreateLease(f.ctx, &types.MsgCreateLease{
				Creator:       lessee,
				ResourceId:    resource.ResourceId,
				Lessee:        lessee,
				BillingPeriod: tc.billingPeriod,
				PeriodCount:   tc.periodCount,
			})
			require.NoError(t, err)

			wantTotal := testUOR(tc.wantTotal)
			require.Equal(t, sdk.NewCoins(testUOR("10000").Sub(wantTotal)), f.bankKeeper.balanceFor(f.addressCodec, t, lessee))
			require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.balanceFor(f.addressCodec, t, owner).AmountOf(amount.BaseDenom))
			require.Equal(t, sdk.NewCoins(wantTotal), f.bankKeeper.moduleBalanceFor(types.ModuleName))

			liability, err := f.keeper.EscrowLiabilityUor.Get(f.ctx)
			require.NoError(t, err)
			require.Equal(t, wantTotal, liability)

			lease, err := f.keeper.GetLeaseRecord(f.ctx, resp.LeaseId)
			require.NoError(t, err)
			require.Equal(t, owner, lease.Payee)
			require.Equal(t, tc.billingPeriod, lease.BillingPeriod)
			require.Equal(t, tc.periodCount, lease.PeriodCount)
			require.Equal(t, testUOR(tc.wantUnit), lease.UnitPriceUor)
			require.Equal(t, wantTotal, lease.TotalPriceUor)
			require.Equal(t, amount.ZeroUORCoin(), lease.PaidOutUor)
			require.Equal(t, amount.ZeroUORCoin(), lease.RefundedUor)
			require.Equal(t, tc.wantTerm, lease.TermSeconds)
			require.Equal(t, int64(types.DefaultActivationTimeoutSeconds), lease.ActivationDeadline)
			require.Zero(t, lease.StartAt)
			require.Zero(t, lease.EndAt)

			indexed, err := f.keeper.LeaseActivationDeadlineQueue.Has(
				f.ctx,
				collections.Join(lease.ActivationDeadline, lease.LeaseId),
			)
			require.NoError(t, err)
			require.True(t, indexed)
		})
	}
}

func TestMsgServer_CreateLeaseBankFailureLeavesStateUntouched(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	lessee := testAddress(t, 44)
	resource := validResourceListing(t, 1, 45, 1, types.ResourceStatusAvailable)
	resource.MonthlyPriceUor = testUOR("100")
	resource.YearlyPriceUor = testUOR("1000")
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	f.bankKeeper.setSpendable(f.addressCodec, t, lessee, sdk.NewCoins(testUOR("1000")))
	f.bankKeeper.accountToModuleErr = fmt.Errorf("bank write rejected")

	_, err := ms.CreateLease(f.ctx, &types.MsgCreateLease{
		Creator:       lessee,
		ResourceId:    resource.ResourceId,
		Lessee:        lessee,
		BillingPeriod: types.BillingPeriodMonth,
		PeriodCount:   1,
	})
	require.ErrorContains(t, err, "bank write rejected")
	hasLease, hasErr := f.keeper.LeaseRecords.Has(f.ctx, 1)
	require.NoError(t, hasErr)
	require.False(t, hasLease)
	nextLeaseID, nextErr := f.keeper.NextLeaseID.Get(f.ctx)
	require.NoError(t, nextErr)
	require.Equal(t, uint64(1), nextLeaseID)
	liability, liabilityErr := f.keeper.EscrowLiabilityUor.Get(f.ctx)
	require.Error(t, liabilityErr)
	require.Equal(t, sdkmath.ZeroInt(), f.bankKeeper.moduleBalanceFor(types.ModuleName).AmountOf(amount.BaseDenom))
	_ = liability
}

func TestMsgServer_UpdateResourceOnlyChangesFutureLeasePriceSnapshots(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	// Resource 目录由唯一官方 Operator 管理；两个普通账户只承担前后两笔 Lease 的购买者角色。
	owner := testResourceOperator(t)
	firstLessee := testAddress(t, 47)
	secondLessee := testAddress(t, 48)

	register := validMonthlyYearlyRegisterMessage(t, owner)
	resourceResp, err := ms.RegisterResource(f.ctx, register)
	require.NoError(t, err)
	f.bankKeeper.setSpendable(f.addressCodec, t, firstLessee, sdk.NewCoins(testUOR("1000")))
	f.bankKeeper.setSpendable(f.addressCodec, t, secondLessee, sdk.NewCoins(testUOR("1000")))

	firstResp, err := ms.CreateLease(f.ctx, &types.MsgCreateLease{
		Creator: firstLessee, ResourceId: resourceResp.ResourceId, Lessee: firstLessee,
		BillingPeriod: types.BillingPeriodMonth, PeriodCount: 1,
	})
	require.NoError(t, err)

	_, err = ms.UpdateResource(f.ctx, &types.MsgUpdateResource{
		Creator: owner, ResourceId: resourceResp.ResourceId,
		Name: register.Name, Region: register.Region, SpecSummary: register.SpecSummary,
		MonthlyPriceUor: testUOR("150"), YearlyPriceUor: testUOR("1200"),
		PayoutAddress: register.PayoutAddress,
		Status:        types.ResourceStatusAvailable, CapacitySlots: 2,
	})
	require.NoError(t, err)

	secondResp, err := ms.CreateLease(f.ctx, &types.MsgCreateLease{
		Creator: secondLessee, ResourceId: resourceResp.ResourceId, Lessee: secondLessee,
		BillingPeriod: types.BillingPeriodMonth, PeriodCount: 1,
	})
	require.NoError(t, err)

	firstLease, err := f.keeper.GetLeaseRecord(f.ctx, firstResp.LeaseId)
	require.NoError(t, err)
	secondLease, err := f.keeper.GetLeaseRecord(f.ctx, secondResp.LeaseId)
	require.NoError(t, err)
	require.Equal(t, testUOR("100"), firstLease.UnitPriceUor)
	require.Equal(t, testUOR("100"), firstLease.TotalPriceUor)
	require.Equal(t, testUOR("150"), secondLease.UnitPriceUor)
	require.Equal(t, testUOR("150"), secondLease.TotalPriceUor)
}
