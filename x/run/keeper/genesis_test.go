package keeper_test

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	"orchain/x/run/types"
)

func TestGenesisRoundTripPreservesGlobalAuthorizationAccounting(t *testing.T) {
	creator := testAddress(t, 1)
	state := validRunGenesisState(t, creator, testAddress(t, 2))
	f := initFixture(t)

	require.NoError(t, f.keeper.InitGenesis(f.ctx, state))
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	// 授权、当前指针、Run 与扣费流水共同构成可审计账本，
	// 任一集合在导出时丢失都会使 spent_uor 或 charged_uor 无法复算。
	require.EqualExportedValues(t, state.Params, exported.Params)
	require.EqualExportedValues(t, state.Authorizations, exported.Authorizations)
	require.EqualExportedValues(t, state.CurrentAuthorizations, exported.CurrentAuthorizations)
	require.EqualExportedValues(t, state.Runs, exported.Runs)
	require.EqualExportedValues(t, state.RunUsageCharges, exported.RunUsageCharges)
	require.Equal(t, state.NextRunId, exported.NextRunId)
	require.Equal(t, state.NextAuthorizationId, exported.NextAuthorizationId)
}

func TestInitGenesisCanonicalizesEveryAuthorizationActorBeforeWriting(t *testing.T) {
	creator := testAddress(t, 1)
	payee := testAddress(t, 2)
	state := validRunGenesisState(t, strings.ToUpper(creator), strings.ToUpper(payee))
	state.Params.DefaultRunOperator = strings.ToUpper(state.Params.DefaultRunOperator)
	f := initFixture(t)

	require.NoError(t, f.keeper.InitGenesis(f.ctx, state))
	authorization, err := f.keeper.GetAuthorization(f.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, creator, authorization.Owner)
	run, err := f.keeper.GetRun(f.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, creator, run.Creator)
	require.Equal(t, payee, run.Payee)

	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.Equal(t, creator, exported.CurrentAuthorizations[0].Owner)
	require.Equal(t, testRunOperator(t), exported.Params.DefaultRunOperator)
}

func TestInitGenesisRejectsBrokenAuthorizationReferenceBeforeWriting(t *testing.T) {
	state := validRunGenesisState(t, testAddress(t, 1), testAddress(t, 2))
	state.Runs[0].AuthorizationId = 9
	f := initFixture(t)

	err := f.keeper.InitGenesis(f.ctx, state)
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err))
	// 跨集合外键错误必须在 Params、授权和 Run 任一状态落库前暴露。
	_, runErr := f.keeper.GetRun(f.ctx, 1)
	require.ErrorIs(t, runErr, types.ErrRunNotFound)
	_, authorizationErr := f.keeper.GetAuthorization(f.ctx, 1)
	require.Error(t, authorizationErr)
}

func TestExportGenesisRejectsChargeSumDrift(t *testing.T) {
	state := validRunGenesisState(t, testAddress(t, 1), testAddress(t, 2))
	f := initFixture(t)
	require.NoError(t, f.keeper.InitGenesis(f.ctx, state))

	run := state.Runs[0]
	run.ChargedUor = testUOR(9)
	require.NoError(t, f.keeper.SetRun(f.ctx, run))

	_, err := f.keeper.ExportGenesis(f.ctx)
	require.Error(t, err)
	require.True(t, types.ErrInternal.Is(err))
}

func TestLastAllocatableRunIDExportsWithExhaustedSequence(t *testing.T) {
	state := validRunGenesisState(t, testAddress(t, 1), testAddress(t, 2))
	state.Runs[0].RunId = math.MaxUint64 - 1
	state.RunUsageCharges[0].RunId = math.MaxUint64 - 1
	state.NextRunId = math.MaxUint64
	f := initFixture(t)

	require.NoError(t, f.keeper.InitGenesis(f.ctx, state))
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	// MaxUint64 是“下一次分配应报 overflow”的持久化哨兵，
	// 导出过程不能对它做 +1，也不能回绕到非法的 run_id=0。
	require.Equal(t, uint64(math.MaxUint64), exported.NextRunId)
}

func validRunGenesisState(t *testing.T, creator string, payee string) types.GenesisState {
	t.Helper()
	return types.GenesisState{
		Params: testRunParams(t),
		Authorizations: []types.RunSpendAuthorization{{
			AuthorizationId: 1,
			Owner:           creator,
			SpendLimitUor:   testUOR(100),
			SpentUor:        testUOR(10),
			CreatedAt:       90,
			UpdatedAt:       100,
			ExpiresAt:       1_000,
		}},
		CurrentAuthorizations: []types.CurrentRunAuthorization{{
			Owner:           creator,
			AuthorizationId: 1,
		}},
		Runs: []types.Run{{
			RunId:              1,
			AuthorizationId:    1,
			Creator:            creator,
			Payee:              payee,
			RunType:            types.RunTypeAgent,
			TargetId:           7,
			InputHash:          "input-hash",
			InputUri:           "ipfs://input",
			PriceUor:           testUOR(10),
			ChargedUor:         testUOR(10),
			Status:             types.RunStatusCompleted,
			BillingMode:        registrytypes.AgentBillingModeFixed,
			BaseUor:            testUOR(0),
			InputTokenRateUor:  testUOR(0),
			OutputTokenRateUor: testUOR(0),
			Operator:           testRunOperator(t),
			ResultUri:          "ipfs://result",
			ResultHash:         testResultHash,
			CreatedAt:          100,
			UpdatedAt:          100,
			CreatedHeight:      42,
			ExpiresAt:          18_100,
		}},
		RunUsageCharges: []types.RunUsageCharge{{
			RunId:                 1,
			AuthorizationId:       1,
			UsageSequence:         0,
			ChargedUor:            testUOR(10),
			RunChargedUor:         testUOR(10),
			AuthorizationSpentUor: testUOR(10),
			ResultHash:            testResultHash,
			ChargedAt:             100,
		}},
		NextRunId:           2,
		NextAuthorizationId: 2,
	}
}
