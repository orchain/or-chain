package keeper_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"orchain/internal/platform"
	"orchain/x/resource/types"

	"github.com/stretchr/testify/require"
)

func TestGenesis(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	genesisState := validResourceGenesisState(t, owner, lessee)

	f := initFixture(t)
	// Genesis 中声明 1 uor 托管负债时，Bank Genesis 也必须已为 Resource 模块账户恢复等额余额。
	f.bankKeeper.moduleBalances[types.ModuleName] = sdk.NewCoins(testUOR("1"))
	err := f.keeper.InitGenesis(f.ctx, genesisState)
	require.NoError(t, err)
	got, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.NotNil(t, got)

	require.EqualExportedValues(t, genesisState.Params, got.Params)
	require.EqualExportedValues(t, genesisState.ResourceListings, got.ResourceListings)
	require.EqualExportedValues(t, genesisState.LeaseRecords, got.LeaseRecords)
	require.Equal(t, genesisState.NextResourceId, got.NextResourceId)
	require.Equal(t, genesisState.NextLeaseId, got.NextLeaseId)
}

func TestInitGenesisCanonicalizesResourceAddresses(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	operator := testAddress(t, 3)
	state := validResourceGenesisState(t, strings.ToUpper(owner), strings.ToUpper(lessee))
	state.Params.DefaultResourceOperator = strings.ToUpper(operator)
	state.LeaseRecords[0].Status = types.LeaseStatusActive
	state.LeaseRecords[0].Operator = strings.ToUpper(operator)
	state.LeaseRecords[0].StartAt = 100
	state.LeaseRecords[0].EndAt = 100 + types.MonthTermSeconds
	state.LeaseRecords[0].PaidOutUor = state.LeaseRecords[0].TotalPriceUor
	state.EscrowLiabilityUor = testUOR("0")
	state.ResourceListings[0].Name = "  A100 Node  "
	state.ResourceListings[0].Region = "  us-east  "
	state.ResourceListings[0].SpecSummary = "  A100 80G x 1  "

	f := initFixture(t)
	require.NoError(t, f.keeper.InitGenesis(f.ctx, state))
	params, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	resource, err := f.keeper.GetResourceListing(f.ctx, 1)
	require.NoError(t, err)
	lease, err := f.keeper.GetLeaseRecord(f.ctx, 1)
	require.NoError(t, err)

	// Genesis 可接受合法的全大写 Bech32，但落库必须统一为 codec canonical 文本，保证权限、筛选和 EVM 事件口径一致。
	require.Equal(t, operator, params.DefaultResourceOperator)
	require.Equal(t, owner, resource.Owner)
	require.Equal(t, owner, resource.PayoutAddress)
	require.Equal(t, lessee, lease.Lessee)
	require.Equal(t, operator, lease.Operator)
	// 原生 Register/Update 会去除展示文本首尾空白；Genesis 也必须落成相同规范值，
	// 否则 region 精确筛选会因导入方式不同而无法命中同一地域。
	require.Equal(t, "A100 Node", resource.Name)
	require.Equal(t, "us-east", resource.Region)
	require.Equal(t, "A100 80G x 1", resource.SpecSummary)

	// Genesis 直接恢复的 active 租约也必须同步重建生命周期派生索引；
	// 否则首个 BeginBlock 看不到到期任务，容量计数也会错误地把已占用槽位当成空闲。
	indexReady, err := f.keeper.LeaseLifecycleIndexReady.Get(f.ctx)
	require.NoError(t, err)
	require.True(t, indexReady)
	occupied, err := f.keeper.ResourceOccupiedLeaseCount.Get(f.ctx, resource.ResourceId)
	require.NoError(t, err)
	require.Equal(t, uint64(1), occupied)
	hasExpiry, err := f.keeper.LeaseExpiryQueue.Has(f.ctx, collections.Join(lease.EndAt, lease.LeaseId))
	require.NoError(t, err)
	require.True(t, hasExpiry)
}

func TestInitGenesisRejectsProtectedPayoutAddressBeforeMutation(t *testing.T) {
	state := validResourceGenesisState(t, testAddress(t, 1), testAddress(t, 2))
	f := initFixture(t)
	protectedPayout, err := f.addressCodec.BytesToString(platform.ResourcePrecompileAddress.Bytes())
	require.NoError(t, err)
	state.ResourceListings[0].PayoutAddress = protectedPayout

	err = f.keeper.InitGenesis(f.ctx, state)

	require.ErrorContains(t, err, "protected or non-signable")
	require.True(t, types.ErrInvalidRequest.Is(err))
	// 非法收款地址必须在写入 Params、Resource、Lease 和派生索引前失败，防止 Genesis 启动留下半截状态。
	_, getErr := f.keeper.GetResourceListing(f.ctx, 1)
	require.ErrorIs(t, getErr, types.ErrResourceNotFound)
}

func TestExportGenesisCanonicalizesLegacyResourceText(t *testing.T) {
	f := initFixture(t)
	resource := validResourceListing(t, 1, 1, 1, types.ResourceStatusAvailable)
	resource.Name = "  Legacy A100  "
	resource.Region = "  us-east  "
	resource.SpecSummary = "  A100 80G x 1  "
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	// 测试直接写入 Resource 1 时也必须同步模拟合法发号状态；
	// ExportGenesis 不再替状态构造者扫描主表修复落后的 next_resource_id。
	require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))

	genesis, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.Len(t, genesis.ResourceListings, 1)
	// 导出是旧状态迁移边界；把历史 Genesis 留下的首尾空白收敛后，导出的快照才能按当前写路径重放。
	require.Equal(t, "Legacy A100", genesis.ResourceListings[0].Name)
	require.Equal(t, "us-east", genesis.ResourceListings[0].Region)
	require.Equal(t, "A100 80G x 1", genesis.ResourceListings[0].SpecSummary)
}

func TestValidateGenesisRejectsMissingResourceNextIDs(t *testing.T) {
	state := validResourceGenesisState(t, testAddress(t, 1), testAddress(t, 2))
	state.NextResourceId = 0
	state.NextLeaseId = 0
	f := initFixture(t)

	// 新 Genesis 必须显式声明两个发号序列，不能在校验或初始化阶段隐式推导；
	// 这样运行期遇到缺失序列时才能安全地直接拒绝交易。
	err := f.keeper.ValidateGenesisState(state)
	require.ErrorContains(t, err, "next_resource_id")
	require.True(t, types.ErrInvalidRequest.Is(err), "missing Resource next ids should be invalid genesis: %v", err)
}

func TestExportGenesisRejectsMissingNextResourceID(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      math.MaxUint64,
		Owner:           owner,
		PayoutAddress:   owner,
		Name:            "Overflow Resource",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("1"),
		YearlyPriceUor:  testUOR("1"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))
	require.NoError(t, f.keeper.NextResourceID.Remove(f.ctx))

	_, err := f.keeper.ExportGenesis(f.ctx)

	// 重置链后导出要求 next_resource_id 必须存在，不再遍历资源主表尝试推导。
	require.ErrorContains(t, err, "not found")
}

func TestExportGenesisRejectsMissingNextLeaseID(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      1,
		Owner:           owner,
		PayoutAddress:   owner,
		Name:            "A100 Node",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("1"),
		YearlyPriceUor:  testUOR("1"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))
	lease := validV4LeaseRecord(math.MaxUint64, 1, lessee, owner, "", types.LeaseStatusCreated)
	require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
	require.NoError(t, f.keeper.EscrowLiabilityUor.Set(f.ctx, testUOR("1")))
	f.bankKeeper.moduleBalances[types.ModuleName] = sdk.NewCoins(testUOR("1"))
	require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))
	require.NoError(t, f.keeper.NextLeaseID.Remove(f.ctx))

	_, err := f.keeper.ExportGenesis(f.ctx)

	// Lease 序列是可重启性的必需状态；缺失时导出直接失败，不再执行 max+1。
	require.ErrorContains(t, err, "not found")
}

func TestExportGenesisRejectsCorruptedNextResourceID(t *testing.T) {
	f := initFixture(t)
	// next_resource_id 坏值不能被 ExportGenesis 当成旧状态缺字段，否则导出的资源发号会倒退。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextResourceIDKey.Bytes(), []byte("bad-next-resource-id"))

	got, err := f.keeper.ExportGenesis(f.ctx)

	require.Error(t, err)
	require.Nil(t, got)
}

func TestExportGenesisRejectsCorruptedNextLeaseID(t *testing.T) {
	f := initFixture(t)
	// next_lease_id 坏值必须阻止 genesis 导出，避免租赁主键序列被错误重建。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextLeaseIDKey.Bytes(), []byte("bad-next-lease-id"))

	got, err := f.keeper.ExportGenesis(f.ctx)

	require.Error(t, err)
	require.Nil(t, got)
}

func TestExportGenesisRejectsMismatchedResourceAndLeaseIDs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fixture, string, string)
		want  string
	}{
		{
			name: "resource id mismatch",
			setup: func(f *fixture, owner string, _ string) {
				require.NoError(t, f.keeper.ResourceListings.Set(f.ctx, 1, types.ResourceListing{
					ResourceId:      2,
					Owner:           owner,
					PayoutAddress:   owner,
					Name:            "Resource",
					Region:          "us-east",
					SpecSummary:     "A100 80G x 1",
					MonthlyPriceUor: testUOR("1"),
					YearlyPriceUor:  testUOR("1"),
					Status:          types.ResourceStatusAvailable,
					CapacitySlots:   1,
				}))
			},
			want: "resource_id",
		},
		{
			name: "lease id mismatch",
			setup: func(f *fixture, owner string, lessee string) {
				require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
					ResourceId:      1,
					Owner:           owner,
					PayoutAddress:   owner,
					Name:            "Resource",
					Region:          "us-east",
					SpecSummary:     "A100 80G x 1",
					MonthlyPriceUor: testUOR("1"),
					YearlyPriceUor:  testUOR("1"),
					Status:          types.ResourceStatusAvailable,
					CapacitySlots:   1,
				}))
				require.NoError(t, f.keeper.LeaseRecords.Set(f.ctx, 1, types.LeaseRecord{
					LeaseId:    2,
					ResourceId: 1,
					Lessee:     lessee,
					Status:     types.LeaseStatusCancelled,
					StartAt:    100,
					EndAt:      200,
				}))
			},
			want: "lease_id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := testAddress(t, 1)
			lessee := testAddress(t, 2)
			f := initFixture(t)
			tc.setup(f, owner, lessee)

			_, err := f.keeper.ExportGenesis(f.ctx)

			require.ErrorContains(t, err, tc.want)
			// Resource 导出不能携带 key/value 主键漂移，否则资源和租赁关系重启后会无法可信关联。
			require.True(t, types.ErrInternal.Is(err), "mismatched Resource export state should use Resource internal error: %v", err)
		})
	}
}

func TestExportGenesisRejectsInvalidResourceBusinessState(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      1,
		Owner:           owner,
		PayoutAddress:   owner,
		Name:            "A100 Node",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))
	lease := validV4LeaseRecord(1, 1, lessee, owner, "", types.LeaseStatusCreated)
	// 只破坏状态枚举，其余套餐与托管快照保持合法，确保导出错误定位到 status。
	lease.Status = "corrupted"
	require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
	require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))
	require.NoError(t, f.keeper.NextLeaseID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "status")
	require.True(t, types.ErrInternal.Is(err), "invalid exported Resource business state should use Resource internal error: %v", err)
}

func TestExportGenesisRejectsInvalidStoredResourceSpecSummary(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:    1,
		Owner:         owner,
		PayoutAddress: owner,
		Name:          "Unspecified Resource",
		Region:        "us-east",
		// 导出的资源会重新成为市场目录数据，不能携带无法展示规格能力的空 spec_summary。
		SpecSummary:     " ",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))
	require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "spec_summary")
	require.True(t, types.ErrInternal.Is(err), "invalid exported spec_summary should use Resource internal error: %v", err)
}

func TestExportGenesisRejectsInvalidStoredResourceAddress(t *testing.T) {
	f := initFixture(t)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId: 1,
		// resource.owner 是收款和更新权限锚点，导出时必须保证它仍是可导入的链地址。
		Owner:           "invalid-owner",
		PayoutAddress:   testAddress(t, 9),
		Name:            "Broken Owner Resource",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))
	require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "resource owner")
	require.True(t, types.ErrInternal.Is(err), "invalid exported Resource owner should use Resource internal error: %v", err)
}

func TestInitGenesisRejectsInvalidState(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	tests := []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{
			name: "lease must reference existing resource",
			mutate: func(state *types.GenesisState) {
				// 租赁引用不存在的资源会让查询和容量刷新都失去锚点，导入时必须拒绝。
				state.LeaseRecords[0].ResourceId = 99
			},
		},
		{
			name: "resource spec summary cannot be empty",
			mutate: func(state *types.GenesisState) {
				// InitGenesis 不能绕过 RegisterResource，把没有规格摘要的资源直接放进市场目录。
				state.ResourceListings[0].SpecSummary = " "
			},
		},
		{
			name: "full resource cannot be available",
			mutate: func(state *types.GenesisState) {
				state.ResourceListings[0].CapacitySlots = 1
				state.ResourceListings[0].Status = types.ResourceStatusAvailable
			},
		},
		{
			name: "non full resource cannot be leased",
			mutate: func(state *types.GenesisState) {
				// valid fixture 只有 1 个占用租赁和 2 个容量槽，状态应保持 available。
				state.ResourceListings[0].Status = types.ResourceStatusLeased
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			genesisState := validResourceGenesisState(t, owner, lessee)
			tc.mutate(&genesisState)

			f := initFixture(t)
			err := f.keeper.InitGenesis(f.ctx, genesisState)

			require.Error(t, err)
			require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid genesis error, got %v", err)
		})
	}
}

func TestInitGenesisDoesNotPersistPartialStateWhenAddressValidationFails(t *testing.T) {
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)
	genesisState := validResourceGenesisState(t, owner, lessee)
	genesisState.Params.MaxRegionLength = testResourceParams(t).MaxRegionLength + 1
	// 资源本身已经合法，如果后续 Lease lessee 地址无效，导入失败时不能留下资源挂牌半截状态。
	genesisState.LeaseRecords[0].Lessee = "invalid-lessee"

	f := initFixture(t)
	err := f.keeper.InitGenesis(f.ctx, genesisState)

	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid genesis error, got %v", err)
	params, paramsErr := f.keeper.Params.Get(f.ctx)
	require.NoError(t, paramsErr)
	require.Equal(t, testResourceParams(t), params)
	_, resourceErr := f.keeper.GetResourceListing(f.ctx, genesisState.ResourceListings[0].ResourceId)
	require.Error(t, resourceErr)
	require.True(t, types.ErrResourceNotFound.Is(resourceErr), "expected resource to remain absent, got %v", resourceErr)
}

func TestInitGenesisRejectsNonEVMAddressLengthsBeforeMutation(t *testing.T) {
	for _, length := range []int{19, 21} {
		for _, field := range []string{"resource owner", "lease lessee", "lease operator"} {
			t.Run(fmt.Sprintf("%s/%d_bytes", field, length), func(t *testing.T) {
				state := validResourceGenesisState(t, testAddress(t, 1), testAddress(t, 2))
				nonEVMAddress := testAddressWithLength(t, 7, length)
				switch field {
				case "resource owner":
					state.ResourceListings[0].Owner = nonEVMAddress
				case "lease lessee":
					state.LeaseRecords[0].Lessee = nonEVMAddress
				case "lease operator":
					state.LeaseRecords[0].Status = types.LeaseStatusActive
					state.LeaseRecords[0].Operator = nonEVMAddress
					state.LeaseRecords[0].StartAt = 100
					state.LeaseRecords[0].EndAt = 100 + types.MonthTermSeconds
					state.LeaseRecords[0].PaidOutUor = state.LeaseRecords[0].TotalPriceUor
					state.EscrowLiabilityUor = testUOR("0")
				}
				f := initFixture(t)

				err := f.keeper.InitGenesis(f.ctx, state)

				// InitGenesis 是绕过 Msg 的唯一合法批量写入口，也必须在任何记录落库前执行相同的 EVM 地址长度约束。
				require.ErrorContains(t, err, "20 bytes")
				require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM genesis %s should be invalid request: %v", field, err)
				_, getErr := f.keeper.GetResourceListing(f.ctx, 1)
				require.ErrorIs(t, getErr, types.ErrResourceNotFound)
			})
		}
	}
}

func TestInitGenesisRejectsZeroActorAddressesBeforeMutation(t *testing.T) {
	zeroAddress := testAddressWithLength(t, 0, 20)
	for _, field := range []string{"resource owner", "lease lessee", "lease operator"} {
		t.Run(field, func(t *testing.T) {
			state := validResourceGenesisState(t, testAddress(t, 1), testAddress(t, 2))
			switch field {
			case "resource owner":
				state.ResourceListings[0].Owner = zeroAddress
			case "lease lessee":
				state.LeaseRecords[0].Lessee = zeroAddress
			case "lease operator":
				state.LeaseRecords[0].Status = types.LeaseStatusActive
				state.LeaseRecords[0].Operator = zeroAddress
				state.LeaseRecords[0].StartAt = 100
				state.LeaseRecords[0].EndAt = 100 + types.MonthTermSeconds
				state.LeaseRecords[0].PaidOutUor = state.LeaseRecords[0].TotalPriceUor
				state.EscrowLiabilityUor = testUOR("0")
			}
			f := initFixture(t)

			err := f.keeper.InitGenesis(f.ctx, state)

			// Genesis 可绕过交易签名直接注入 actor；必须在写入任何主记录和派生索引前拒绝零地址，
			// 否则会产生无人可管理的资源、不可追责租约或无法使用的历史 operator。
			require.ErrorContains(t, err, "zero address")
			require.True(t, types.ErrInvalidRequest.Is(err), "zero genesis %s should be invalid request: %v", field, err)
			_, getErr := f.keeper.GetResourceListing(f.ctx, 1)
			require.ErrorIs(t, getErr, types.ErrResourceNotFound)
		})
	}
}

func TestExportGenesisRejectsNonEVMStoredAddressLengths(t *testing.T) {
	for _, length := range []int{19, 21} {
		for _, field := range []string{"resource owner", "lease lessee", "lease operator"} {
			t.Run(fmt.Sprintf("%s/%d_bytes", field, length), func(t *testing.T) {
				f := initFixture(t)
				resource := validResourceListing(t, 1, 1, 2, types.ResourceStatusAvailable)
				lease := validV4LeaseRecord(
					1,
					1,
					testAddress(t, 2),
					resource.Owner,
					"",
					types.LeaseStatusCreated,
				)
				nonEVMAddress := testAddressWithLength(t, 7, length)
				switch field {
				case "resource owner":
					resource.Owner = nonEVMAddress
				case "lease lessee":
					lease.Lessee = nonEVMAddress
				case "lease operator":
					lease.Status = types.LeaseStatusActive
					lease.Operator = nonEVMAddress
					lease.StartAt = 100
					lease.EndAt = 100 + types.MonthTermSeconds
					lease.PaidOutUor = lease.TotalPriceUor
				}
				require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
				require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
				require.NoError(t, f.keeper.NextResourceID.Set(f.ctx, 2))
				require.NoError(t, f.keeper.NextLeaseID.Set(f.ctx, 2))

				_, err := f.keeper.ExportGenesis(f.ctx)

				// 导出的 Genesis 必须可以被相同版本节点重新导入；非 EVM 长度地址不能被静默写入快照。
				require.ErrorContains(t, err, "20 bytes")
				require.True(t, types.ErrInternal.Is(err), "non-EVM exported %s should be internal: %v", field, err)
			})
		}
	}
}

func validResourceGenesisState(t *testing.T, owner string, lessee string) types.GenesisState {
	t.Helper()
	return types.GenesisState{
		Params: testResourceParams(t),
		ResourceListings: []types.ResourceListing{
			{
				ResourceId:      1,
				Owner:           owner,
				PayoutAddress:   owner,
				Name:            "A100 Node",
				Region:          "us-east",
				SpecSummary:     "A100 80G x 1",
				MonthlyPriceUor: testUOR("2000000000000000000"),
				YearlyPriceUor:  testUOR("2000000000000000000"),
				Status:          types.ResourceStatusAvailable,
				CapacitySlots:   2,
				CreatedAt:       100,
				UpdatedAt:       100,
			},
		},
		LeaseRecords: []types.LeaseRecord{
			validV4LeaseRecord(1, 1, lessee, owner, "", types.LeaseStatusCreated),
		},
		NextResourceId:     2,
		NextLeaseId:        2,
		EscrowLiabilityUor: testUOR("1"),
	}
}
