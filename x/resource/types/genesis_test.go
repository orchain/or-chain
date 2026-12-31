package types_test

import (
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"orchain/x/resource/types"
)

// validResourceGenesisParams 模拟部署入口已经显式写入 Resource Operator 的 Genesis 参数。
func validResourceGenesisParams() types.Params {
	params := types.DefaultParams()
	operatorBytes := make([]byte, 20)
	for index := range operatorBytes {
		operatorBytes[index] = 0x73
	}
	operator, err := sdk.Bech32ifyAddressBytes("origins", operatorBytes)
	if err != nil {
		panic(err)
	}
	params.DefaultResourceOperator = operator
	return params
}

func TestGenesisState_Validate(t *testing.T) {
	owner := resourceParamsTestAddress(t, 0x41)
	tests := []struct {
		desc     string
		genState *types.GenesisState
		valid    bool
	}{
		{
			desc:     "default template requires operator injection",
			genState: types.DefaultGenesis(),
			valid:    false,
		},
		{
			desc: "explicitly configured default is valid",
			genState: &types.GenesisState{
				Params:         validResourceGenesisParams(),
				NextResourceId: 1,
				NextLeaseId:    1,
			},
			valid: true,
		},
		{
			desc: "explicit empty records with next ids are valid",
			genState: &types.GenesisState{
				Params:           validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{},
				LeaseRecords:     []types.LeaseRecord{},
				NextResourceId:   1,
				NextLeaseId:      1,
			},
			valid: true,
		},
		{
			desc: "next resource id must be greater than existing ids",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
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
					},
				},
				NextResourceId: 1,
				NextLeaseId:    1,
			},
			valid: false,
		},
		{
			desc: "resource region cannot be empty",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   1,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    1,
			},
			// RegisterResource 创建入口要求 region，genesis 不能导入运行时无法创建的无地域资源。
			valid: false,
		},
		{
			desc: "resource name cannot exceed params max length",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId: 1,
						Owner:      owner,
						// RegisterResource 会按 max_resource_name_length 限制资源名，genesis 必须使用相同边界。
						Name:            strings.Repeat("R", int(types.DefaultMaxResourceNameLength)+1),
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   1,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    1,
			},
			valid: false,
		},
		{
			desc: "resource region cannot exceed params max length",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId: 1,
						Owner:      owner,
						Name:       "A100 Node",
						// region 是链上筛选字段，不能通过 genesis 写入超过 max_region_length 的值。
						Region:          strings.Repeat("r", int(types.DefaultMaxRegionLength)+1),
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   1,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    1,
			},
			valid: false,
		},
		{
			desc: "resource spec summary cannot be empty",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId: 1,
						Owner:      owner,
						Name:       "A100 Node",
						Region:     "us-east",
						// spec_summary 用于描述 GPU 型号、显存和架构等关键能力，genesis 不能导入空规格摘要。
						SpecSummary:     " ",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   1,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    1,
			},
			valid: false,
		},
		{
			desc: "lease end must be later than start",
			genState: &types.GenesisState{
				Params:         validResourceGenesisParams(),
				NextResourceId: 1,
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 1,
						Lessee:     owner,
						Status:     types.LeaseStatusCreated,
						StartAt:    100,
						EndAt:      100,
					},
				},
				NextLeaseId: 2,
			},
			valid: false,
		},
		{
			desc: "active lease must include operator",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusLeased,
						CapacitySlots:   1,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 1,
						Lessee:     owner,
						Status:     types.LeaseStatusActive,
						StartAt:    100,
						EndAt:      200,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    2,
			},
			// active/expired/cancelled 都必须由资源执行器更新，operator 是审计字段。
			valid: false,
		},
		{
			desc: "created lease cannot include operator",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusLeased,
						CapacitySlots:   1,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 1,
						Lessee:     owner,
						Status:     types.LeaseStatusCreated,
						// created 只能由 CreateLease 生成，运行时不会写 operator；
						// operator 一旦存在就表示平台资源执行器已经回写过状态。
						Operator: validResourceGenesisParams().DefaultResourceOperator,
						StartAt:  100,
						EndAt:    3700,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    2,
			},
			valid: false,
		},
		{
			desc: "active lease can preserve historical rotated operator",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						PayoutAddress:   owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusLeased,
						CapacitySlots:   1,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:            1,
						ResourceId:         1,
						Lessee:             owner,
						Status:             types.LeaseStatusActive,
						Operator:           owner,
						StartAt:            100,
						EndAt:              100 + types.MonthTermSeconds,
						CreatedAt:          100,
						UpdatedAt:          100,
						Payee:              owner,
						BillingPeriod:      types.BillingPeriodMonth,
						PeriodCount:        1,
						UnitPriceUor:       testUOR("1"),
						TotalPriceUor:      testUOR("1"),
						PaidOutUor:         testUOR("1"),
						RefundedUor:        testUOR("0"),
						TermSeconds:        types.MonthTermSeconds,
						ActivationDeadline: 100 + int64(types.DefaultActivationTimeoutSeconds),
					},
				},
				NextResourceId:     2,
				NextLeaseId:        2,
				EscrowLiabilityUor: testUOR("0"),
			},
			// Lease.operator 是最近一次资源回写账号的历史审计值；
			// default_resource_operator 轮换后，旧 active 租约仍应可导入，后续写权限由当前 Params 校验。
			valid: true,
		},
		{
			desc: "lease must reference existing resource",
			genState: &types.GenesisState{
				Params:         validResourceGenesisParams(),
				NextResourceId: 1,
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 99,
						Lessee:     owner,
						Status:     types.LeaseStatusCreated,
						StartAt:    100,
						EndAt:      200,
					},
				},
				NextLeaseId: 2,
			},
			valid: false,
		},
		{
			desc: "lease start cannot be negative",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   2,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 1,
						Lessee:     owner,
						Status:     types.LeaseStatusCreated,
						// 时间/区块高度语义不允许负数，防止原生 genesis 导入 EVM 入口无法产生的状态。
						StartAt: -1,
						EndAt:   200,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    2,
			},
			valid: false,
		},
		{
			desc: "occupied leases cannot exceed resource capacity",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusLeased,
						CapacitySlots:   1,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{LeaseId: 1, ResourceId: 1, Lessee: owner, Status: types.LeaseStatusCreated, StartAt: 100, EndAt: 200},
					{LeaseId: 2, ResourceId: 1, Lessee: resourceParamsTestAddress(t, 0x42), Status: types.LeaseStatusActive, StartAt: 100, EndAt: 200},
				},
				NextResourceId: 2,
				NextLeaseId:    3,
			},
			valid: false,
		},
		{
			desc: "full resource cannot be available",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusAvailable,
						CapacitySlots:   1,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{LeaseId: 1, ResourceId: 1, Lessee: owner, Status: types.LeaseStatusCreated, StartAt: 100, EndAt: 200},
				},
				NextResourceId: 2,
				NextLeaseId:    2,
			},
			valid: false,
		},
		{
			desc: "non full resource cannot be leased",
			genState: &types.GenesisState{
				Params: validResourceGenesisParams(),
				ResourceListings: []types.ResourceListing{
					{
						ResourceId:      1,
						Owner:           owner,
						Name:            "A100 Node",
						Region:          "us-east",
						SpecSummary:     "A100 80G x 1",
						MonthlyPriceUor: testUOR("1"),
						YearlyPriceUor:  testUOR("1"),
						Status:          types.ResourceStatusLeased,
						CapacitySlots:   2,
					},
				},
				LeaseRecords: []types.LeaseRecord{
					{
						LeaseId:    1,
						ResourceId: 1,
						Lessee:     owner,
						Status:     types.LeaseStatusCreated,
						StartAt:    100,
						EndAt:      200,
					},
				},
				NextResourceId: 2,
				NextLeaseId:    2,
			},
			// leased 是容量满载的派生状态；未满资源导入为 leased 会阻断后续正常租赁。
			valid: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.desc, func(t *testing.T) {
			err := tc.genState.Validate()
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestGenesisStateRejectsEscrowLiabilityMismatch(t *testing.T) {
	owner := resourceParamsTestAddress(t, 0x41)
	state := types.GenesisState{
		Params: validResourceGenesisParams(),
		ResourceListings: []types.ResourceListing{{
			ResourceId: 1, Owner: owner, PayoutAddress: owner, Name: "H100", Region: "ap-southeast", SpecSummary: "H100 80G",
			MonthlyPriceUor: testUOR("1000"), YearlyPriceUor: testUOR("10000"),
			Status: types.ResourceStatusLeased, CapacitySlots: 1,
		}},
		LeaseRecords: []types.LeaseRecord{{
			LeaseId: 1, ResourceId: 1, Lessee: owner, Status: types.LeaseStatusCreated,
			Payee: owner, BillingPeriod: types.BillingPeriodMonth, PeriodCount: 1,
			UnitPriceUor: testUOR("1000"), TotalPriceUor: testUOR("1000"),
			PaidOutUor: testUOR("0"), RefundedUor: testUOR("0"),
			TermSeconds: types.MonthTermSeconds, ActivationDeadline: 86400,
		}},
		NextResourceId:     2,
		NextLeaseId:        2,
		EscrowLiabilityUor: testUOR("999"),
	}

	err := state.Validate()
	require.ErrorContains(t, err, "escrow_liability_uor")
	state.EscrowLiabilityUor = testUOR("1000")
	require.NoError(t, state.Validate())
}

func TestGenesisStateValidateDirectPayoutLiabilityMatrix(t *testing.T) {
	owner := resourceParamsTestAddress(t, 0x41)
	newLease := func(id uint64, total string, status string) types.LeaseRecord {
		price := testUOR(total)
		lease := types.LeaseRecord{
			LeaseId:            id,
			ResourceId:         1,
			Lessee:             owner,
			Payee:              owner,
			Status:             status,
			CreatedAt:          100,
			UpdatedAt:          100,
			BillingPeriod:      types.BillingPeriodMonth,
			PeriodCount:        1,
			UnitPriceUor:       price,
			TotalPriceUor:      price,
			PaidOutUor:         testUOR("0"),
			RefundedUor:        testUOR("0"),
			TermSeconds:        types.MonthTermSeconds,
			ActivationDeadline: 200,
		}
		switch status {
		case types.LeaseStatusActive:
			lease.Operator = owner
			lease.StartAt = 110
			lease.EndAt = 110 + types.MonthTermSeconds
			lease.PaidOutUor = price
		case types.LeaseStatusCancelled:
			lease.RefundedUor = price
		}
		return lease
	}

	state := types.GenesisState{
		Params: validResourceGenesisParams(),
		ResourceListings: []types.ResourceListing{{
			ResourceId: 1, Owner: owner, PayoutAddress: owner,
			Name: "H100", Region: "ap-southeast", SpecSummary: "H100 80G",
			MonthlyPriceUor: testUOR("600"), YearlyPriceUor: testUOR("600"),
			Status: types.ResourceStatusLeased, CapacitySlots: 2,
		}},
		LeaseRecords: []types.LeaseRecord{
			newLease(1, "600", types.LeaseStatusCreated),
			newLease(2, "900", types.LeaseStatusActive),
			newLease(3, "300", types.LeaseStatusCancelled),
		},
		NextResourceId:     2,
		NextLeaseId:        4,
		EscrowLiabilityUor: testUOR("600"),
	}

	// 聚合负债只包含仍等待激活的 600uor；已付款 active 和已退款 cancelled 都不能再次计入模块余额。
	require.NoError(t, state.Validate())

	state.EscrowLiabilityUor = testUOR("1500")
	require.ErrorContains(t, state.Validate(), "escrow_liability_uor")
	state.EscrowLiabilityUor = testUOR("600")
	state.LeaseRecords[1].PaidOutUor = testUOR("0")
	require.ErrorContains(t, state.Validate(), "fully paid")
}

func TestDefaultGenesisInitializesZeroEscrowLiability(t *testing.T) {
	genesis := types.DefaultGenesis()

	// 即使新链还没有 Lease，也必须把 Resource 模块聚合负债写成规范的 0uor；
	// Coin 零值缺少 denom，后续导出和 Bank 余额守恒检查无法区分损坏状态与真实零负债。
	require.Equal(t, testUOR("0"), genesis.EscrowLiabilityUor)
}

func TestGenesisStateRejectsInvalidUTF8ResourceText(t *testing.T) {
	owner := resourceParamsTestAddress(t, 0x41)
	state := types.DefaultGenesis()
	state.Params = validResourceGenesisParams()
	state.ResourceListings = []types.ResourceListing{
		{
			ResourceId:      1,
			Owner:           owner,
			PayoutAddress:   owner,
			Name:            "A100 Node",
			Region:          string([]byte{0xff}),
			SpecSummary:     "A100 80G x 1",
			MonthlyPriceUor: testUOR("1"),
			YearlyPriceUor:  testUOR("1"),
			Status:          types.ResourceStatusAvailable,
			CapacitySlots:   1,
		},
	}
	state.NextResourceId = 2

	// Genesis 会被 JSON 导入导出；非法 UTF-8 若仅按 rune 数计数，会在序列化时被替换并导致重启后的状态字节不一致。
	require.ErrorContains(t, state.Validate(), "UTF-8")
}

func TestGenesisStateRejectsInvalidResourceAndLeaseTimestamps(t *testing.T) {
	owner := resourceParamsTestAddress(t, 0x41)
	newValidState := func() *types.GenesisState {
		return &types.GenesisState{
			Params: validResourceGenesisParams(),
			ResourceListings: []types.ResourceListing{
				{
					ResourceId:      1,
					Owner:           owner,
					PayoutAddress:   owner,
					Name:            "A100 Node",
					Region:          "us-east",
					SpecSummary:     "A100 80G x 1",
					MonthlyPriceUor: testUOR("1"),
					YearlyPriceUor:  testUOR("1"),
					Status:          types.ResourceStatusAvailable,
					CapacitySlots:   2,
					CreatedAt:       10,
					UpdatedAt:       20,
				},
			},
			LeaseRecords: []types.LeaseRecord{
				{
					LeaseId:    1,
					ResourceId: 1,
					Lessee:     owner,
					Status:     types.LeaseStatusCreated,
					StartAt:    100,
					EndAt:      100 + int64(types.MonthTermSeconds),
					CreatedAt:  10,
					UpdatedAt:  20,
				},
			},
			NextResourceId: 2,
			NextLeaseId:    2,
		}
	}

	tests := []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{
			name: "resource created_at cannot be negative",
			mutate: func(state *types.GenesisState) {
				state.ResourceListings[0].CreatedAt = -1
			},
		},
		{
			name: "resource updated_at cannot precede created_at",
			mutate: func(state *types.GenesisState) {
				state.ResourceListings[0].UpdatedAt = 9
			},
		},
		{
			name: "lease created_at cannot be negative",
			mutate: func(state *types.GenesisState) {
				state.LeaseRecords[0].CreatedAt = -1
			},
		},
		{
			name: "lease updated_at cannot precede created_at",
			mutate: func(state *types.GenesisState) {
				state.LeaseRecords[0].UpdatedAt = 9
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := newValidState()
			tc.mutate(state)

			// created_at/updated_at 是索引增量同步和前端审计时间轴；
			// Genesis 不能导入负时间或倒退时间，否则同一记录的更新顺序无法可靠解释。
			require.ErrorContains(t, state.Validate(), "timestamps")
		})
	}
}

func TestDefaultGenesisStartsWithoutDemoBusinessRecords(t *testing.T) {
	genState := types.DefaultGenesis()

	// 资源市场和租赁记录必须来自 Worker/用户交易，默认 genesis 不再预置 A100/H100 演示资产。
	require.Empty(t, genState.ResourceListings)
	require.Empty(t, genState.LeaseRecords)
	require.Equal(t, uint64(1), genState.NextResourceId)
	require.Equal(t, uint64(1), genState.NextLeaseId)
}
