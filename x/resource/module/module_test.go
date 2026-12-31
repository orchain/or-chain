package resource_test

import (
	"bytes"
	"testing"

	"cosmossdk.io/core/address"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	"orchain/testutil/sample"
	resourcekeeper "orchain/x/resource/keeper"
	resourcemodule "orchain/x/resource/module"
	"orchain/x/resource/types"
)

func TestAppModuleConsensusVersionTracksOperatorOnlyLeaseCancel(t *testing.T) {
	// created Lease 的取消权限会直接改变同一笔交易在共识执行中的成功或失败结果；
	// 即使 Protobuf 和状态编码不变，也必须提升模块版本，避免节点把 v5 与 v6 误认为同一业务规则。
	// v7 沿用 v6 Operator 取消规则，并增加动态 Admin 参数权限。
	require.Equal(t, uint64(7), (resourcemodule.AppModule{}).ConsensusVersion())
}

func TestValidateGenesisRejectsNonEVMAndZeroBusinessAddresses(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(resourcemodule.AppModule{})
	chainAddressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	resourceKeeper := resourcekeeper.NewKeeper(
		runtime.NewKVStoreService(storeKey),
		encCfg.Codec,
		chainAddressCodec,
		authtypes.NewModuleAddress(types.GovModuleName),
		nil,
		sample.AdminKeeper{Codec: chainAddressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)},
	)
	appModule := resourcemodule.NewAppModule(encCfg.Codec, resourceKeeper, nil, nil)

	// 先证明测试基线可通过模块级校验，避免各地址用例被无关的容量、租期或 next_id 规则提前拦截。
	validGenesis := moduleValidationGenesis(t, chainAddressCodec)
	require.NoError(t, appModule.ValidateGenesis(encCfg.Codec, nil, encCfg.Codec.MustMarshalJSON(&validGenesis)))

	tests := []struct {
		name   string
		mutate func(*types.GenesisState)
		want   string
	}{
		{
			name: "resource owner is 19 bytes",
			mutate: func(state *types.GenesisState) {
				state.ResourceListings[0].Owner = moduleAddress(t, chainAddressCodec, 19, 7)
			},
			want: "20 bytes",
		},
		{
			name: "resource owner is zero",
			mutate: func(state *types.GenesisState) {
				state.ResourceListings[0].Owner = moduleAddress(t, chainAddressCodec, 20, 0)
			},
			want: "zero",
		},
		{
			name: "lease lessee is 21 bytes",
			mutate: func(state *types.GenesisState) {
				state.LeaseRecords[0].Lessee = moduleAddress(t, chainAddressCodec, 21, 8)
			},
			want: "20 bytes",
		},
		{
			name: "lease lessee is zero",
			mutate: func(state *types.GenesisState) {
				state.LeaseRecords[0].Lessee = moduleAddress(t, chainAddressCodec, 20, 0)
			},
			want: "zero",
		},
		{
			name: "lease operator is 19 bytes",
			mutate: func(state *types.GenesisState) {
				// operator 只会出现在已激活租约上；先构造合法 active 时间窗，再单独验证地址长度。
				state.LeaseRecords[0].Status = types.LeaseStatusActive
				state.LeaseRecords[0].StartAt = 1
				state.LeaseRecords[0].EndAt = 1 + types.MonthTermSeconds
				state.LeaseRecords[0].PaidOutUor = state.LeaseRecords[0].TotalPriceUor
				state.EscrowLiabilityUor = sdk.NewInt64Coin("uor", 0)
				state.LeaseRecords[0].Operator = moduleAddress(t, chainAddressCodec, 19, 9)
			},
			want: "20 bytes",
		},
		{
			name: "lease operator is zero",
			mutate: func(state *types.GenesisState) {
				// 保持其余 active 财务快照合法，确保失败原因只来自零 operator。
				state.LeaseRecords[0].Status = types.LeaseStatusActive
				state.LeaseRecords[0].StartAt = 1
				state.LeaseRecords[0].EndAt = 1 + types.MonthTermSeconds
				state.LeaseRecords[0].PaidOutUor = state.LeaseRecords[0].TotalPriceUor
				state.EscrowLiabilityUor = sdk.NewInt64Coin("uor", 0)
				state.LeaseRecords[0].Operator = moduleAddress(t, chainAddressCodec, 20, 0)
			},
			want: "zero",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := moduleValidationGenesis(t, chainAddressCodec)
			tc.mutate(&state)

			// 该入口就是 originsd genesis validate 使用的模块合同；必须在真正 InitGenesis 写状态前给出同样的地址错误。
			err := appModule.ValidateGenesis(encCfg.Codec, nil, encCfg.Codec.MustMarshalJSON(&state))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func moduleValidationGenesis(t *testing.T, chainAddressCodec address.Codec) types.GenesisState {
	t.Helper()
	owner := moduleAddress(t, chainAddressCodec, 20, 1)
	lessee := moduleAddress(t, chainAddressCodec, 20, 2)
	params := types.DefaultParams()
	// DefaultParams 不再携带任何环境专用地址；这里显式使用合法 owner 作为测试 Operator，
	// 避免空 Params 提前失败，从而继续精确验证 Resource 与 Lease 业务地址的长度和零地址规则。
	params.DefaultResourceOperator = owner
	return types.GenesisState{
		Params: params,
		ResourceListings: []types.ResourceListing{{
			ResourceId:      1,
			Owner:           owner,
			PayoutAddress:   owner,
			Name:            "Genesis GPU",
			Region:          "ap-east",
			SpecSummary:     "A100 80G x 1",
			MonthlyPriceUor: sdk.NewInt64Coin("uor", 1),
			YearlyPriceUor:  sdk.NewInt64Coin("uor", 10),
			Status:          types.ResourceStatusLeased,
			CapacitySlots:   1,
			CreatedAt:       0,
			UpdatedAt:       0,
		}},
		LeaseRecords: []types.LeaseRecord{{
			LeaseId:            1,
			ResourceId:         1,
			Lessee:             lessee,
			Status:             types.LeaseStatusCreated,
			StartAt:            0,
			EndAt:              0,
			CreatedAt:          0,
			UpdatedAt:          0,
			Payee:              owner,
			BillingPeriod:      types.BillingPeriodMonth,
			PeriodCount:        1,
			UnitPriceUor:       sdk.NewInt64Coin("uor", 1),
			TotalPriceUor:      sdk.NewInt64Coin("uor", 1),
			PaidOutUor:         sdk.NewInt64Coin("uor", 0),
			RefundedUor:        sdk.NewInt64Coin("uor", 0),
			TermSeconds:        types.MonthTermSeconds,
			ActivationDeadline: int64(types.DefaultActivationTimeoutSeconds),
		}},
		EscrowLiabilityUor: sdk.NewInt64Coin("uor", 1),
		NextResourceId:     2,
		NextLeaseId:        2,
	}
}

func moduleAddress(t *testing.T, chainAddressCodec address.Codec, length int, fill byte) string {
	t.Helper()
	// Bech32 语法本身允许任意负载长度；使用同一 codec 编码能精确覆盖“文本合法但不是 EVM 20 字节”与全零地址。
	address, err := chainAddressCodec.BytesToString(bytes.Repeat([]byte{fill}, length))
	require.NoError(t, err)
	return address
}
