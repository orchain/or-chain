package keeper_test

import (
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	runmodule "orchain/x/run/module"
	runtypes "orchain/x/run/types"
)

func TestBeginBlockFailsTimedOutRunWithoutMovingOR(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(100)

	_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(50), ExpiresAt: 1_000,
	})
	require.NoError(t, err)
	response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
	})
	require.NoError(t, err)
	createdRun, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	require.Equal(t, int64(100+18_000), createdRun.ExpiresAt)
	// 创建授权和 Run 都只是建立消费权限与价格快照，不应预扣或冻结钱包 OR。
	require.Equal(t, testUOR(100), testBalance(t, f, creator))
	require.Zero(t, f.bank.sendCalls)

	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(createdRun.ExpiresAt, 0)).
		WithBlockHeight(101)
	appModule := runmodule.NewAppModule(nil, f.keeper, nil)
	require.NoError(t, appModule.BeginBlock(f.ctx))

	run, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusFailed, run.Status)
	require.True(t, run.ChargedUor.IsZero())
	require.Equal(t, testUOR(100), testBalance(t, f, creator))
	require.Zero(t, f.bank.sendCalls)
}

func TestBeginBlockUsesBlockTimeInsteadOfHeight(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(100)

	_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(50), ExpiresAt: 10_000,
	})
	require.NoError(t, err)
	response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
	})
	require.NoError(t, err)

	run, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(run.ExpiresAt-1, 0)).
		WithBlockHeight(1_000_000)
	appModule := runmodule.NewAppModule(nil, f.keeper, nil)
	require.NoError(t, appModule.BeginBlock(f.ctx))

	// 即使区块高度快速增长，只要共识 BlockTime 尚未达到快照 expires_at，Run 就不能提前失败。
	run, err = f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusPending, run.Status)
}

func TestExistingRunExpiryDoesNotChangeAfterParamsUpdate(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(100)

	_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(50), ExpiresAt: 100_000,
	})
	require.NoError(t, err)
	response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
	})
	require.NoError(t, err)
	run, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	originalExpiresAt := run.ExpiresAt

	updatedParams := testRunParams(t)
	updatedParams.RunTimeoutSeconds = 60
	require.NoError(t, f.keeper.Params.Set(f.ctx, updatedParams))
	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(160, 0)).
		WithBlockHeight(101)
	appModule := runmodule.NewAppModule(nil, f.keeper, nil)
	require.NoError(t, appModule.BeginBlock(f.ctx))

	run, err = f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	// 治理把新 Run 默认超时缩短为 60 秒，只能影响参数更新后创建的 Run；
	// 本记录仍使用创建时固化的 18,100，既不提前失败，也不改变可审计的 expires_at。
	require.Equal(t, originalExpiresAt, run.ExpiresAt)
	require.Equal(t, runtypes.RunStatusPending, run.Status)
}

func TestBeginBlockProcessesAtMostOneHundredExpiredRunsPerBlock(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(100)

	_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(100), ExpiresAt: 100_000,
	})
	require.NoError(t, err)
	for index := 0; index < 101; index++ {
		_, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
			Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
		})
		require.NoError(t, err)
	}

	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(100+18_000, 0)).
		WithBlockHeight(101)
	appModule := runmodule.NewAppModule(nil, f.keeper, nil)
	require.NoError(t, appModule.BeginBlock(f.ctx))

	failedCount := 0
	pendingCount := 0
	for runID := uint64(1); runID <= 101; runID++ {
		run, err := f.keeper.GetRun(f.ctx, runID)
		require.NoError(t, err)
		switch run.Status {
		case runtypes.RunStatusFailed:
			failedCount++
		case runtypes.RunStatusPending:
			pendingCount++
		default:
			t.Fatalf("run %d has unexpected status %q", runID, run.Status)
		}
	}
	// 即使同一秒有 101 条 Run 同时过期，单个 BeginBlock 也只能处理固定的 100 条，
	// 避免大批量任务在某个时间点到期时形成无界共识工作量；剩余记录由下一块继续收敛。
	require.Equal(t, 100, failedCount)
	require.Equal(t, 1, pendingCount)

	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(100+18_001, 0)).
		WithBlockHeight(102)
	require.NoError(t, appModule.BeginBlock(f.ctx))

	lastRun, err := f.keeper.GetRun(f.ctx, 101)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusFailed, lastRun.Status)
}

func TestExpiredRunBacklogRejectsTransactionsAtDeadline(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	fixedPayee := testAddress(t, 2)
	tokenPayee := testAddress(t, 3)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	f.registry.agents[2] = validTokenAgent(t, 2, 3)
	setTestBalance(t, f, creator, 10_000)
	f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(100)

	_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(10_000), ExpiresAt: 100_000,
	})
	require.NoError(t, err)

	// ID 1–100 是同秒到期的队列填充项；ID 101 保持 pending，
	// ID 102 是待完成的 Fixed Run，ID 103 是待上报用量的 Token Run。
	// 这样一次 BeginBlock 处理上限后，三个不同交易入口都面对真实的到期积压状态。
	for index := 0; index < 102; index++ {
		_, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
			Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://fixed-input",
		})
		require.NoError(t, err)
	}
	tokenResponse, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 2, InputHash: testInputHash, InputUri: "ipfs://token-input",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(103), tokenResponse.RunId)

	for _, runID := range []uint64{102, 103} {
		_, err = server.UpdateRunStatus(f.ctx, &runtypes.MsgUpdateRunStatus{
			Operator: testRunOperator(t),
			RunId:    runID,
			Status:   runtypes.RunStatusRunning,
		})
		require.NoError(t, err)
	}

	// 所有 Run 的创建时间是 100，协议超时为 18000 秒；
	// 在手工推导的绝对截止时间 18100 执行 BeginBlock，只有 ID 1–100 被终结。
	const expiresAt int64 = 18_100
	f.ctx = sdk.UnwrapSDKContext(f.ctx).
		WithBlockTime(time.Unix(expiresAt, 0)).
		WithBlockHeight(101)
	require.NoError(t, runmodule.NewAppModule(nil, f.keeper, nil).BeginBlock(f.ctx))

	for runID, expectedStatus := range map[uint64]string{
		101: runtypes.RunStatusPending,
		102: runtypes.RunStatusRunning,
		103: runtypes.RunStatusRunning,
	} {
		run, err := f.keeper.GetRun(f.ctx, runID)
		require.NoError(t, err)
		require.Equal(t, expiresAt, run.ExpiresAt)
		require.Equal(t, expectedStatus, run.Status)
	}

	t.Run("拒绝 pending 继续进入 running", func(t *testing.T) {
		_, err := server.UpdateRunStatus(f.ctx, &runtypes.MsgUpdateRunStatus{
			Operator: testRunOperator(t),
			RunId:    101,
			Status:   runtypes.RunStatusRunning,
		})

		require.Error(t, err)
		require.True(t, runtypes.ErrInvalidState.Is(err), "到期 Run 应返回 invalid state: %v", err)
		require.ErrorContains(t, err, "expires_at")
		run, getErr := f.keeper.GetRun(f.ctx, 101)
		require.NoError(t, getErr)
		require.Equal(t, runtypes.RunStatusPending, run.Status)
	})

	t.Run("拒绝 Fixed 完成与扣款", func(t *testing.T) {
		creatorBefore := testBalance(t, f, creator)
		payeeBefore := testBalance(t, f, fixedPayee)
		sendCallsBefore := f.bank.sendCalls

		_, err := server.CompleteRunResult(f.ctx, &runtypes.MsgCompleteRunResult{
			Operator:   testRunOperator(t),
			RunId:      102,
			ResultUri:  "ipfs://late-fixed-result",
			ResultHash: testResultHash,
		})

		require.Error(t, err)
		require.True(t, runtypes.ErrInvalidState.Is(err), "到期完成应返回 invalid state: %v", err)
		require.ErrorContains(t, err, "expires_at")
		run, getErr := f.keeper.GetRun(f.ctx, 102)
		require.NoError(t, getErr)
		require.Equal(t, runtypes.RunStatusRunning, run.Status)
		require.Equal(t, testUOR(0), run.ChargedUor)
		require.Equal(t, creatorBefore, testBalance(t, f, creator))
		require.Equal(t, payeeBefore, testBalance(t, f, fixedPayee))
		require.Equal(t, sendCallsBefore, f.bank.sendCalls)
	})

	t.Run("拒绝 Token 用量上报与扣款", func(t *testing.T) {
		creatorBefore := testBalance(t, f, creator)
		payeeBefore := testBalance(t, f, tokenPayee)
		sendCallsBefore := f.bank.sendCalls

		_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
			Operator:               testRunOperator(t),
			RunId:                  103,
			UsageSequence:          1,
			CumulativeInputTokens:  1_000,
			CumulativeOutputTokens: 0,
			ResultHash:             testResultHash,
		})

		require.Error(t, err)
		require.True(t, runtypes.ErrInvalidState.Is(err), "到期用量上报应返回 invalid state: %v", err)
		require.ErrorContains(t, err, "expires_at")
		run, getErr := f.keeper.GetRun(f.ctx, 103)
		require.NoError(t, getErr)
		require.Equal(t, runtypes.RunStatusRunning, run.Status)
		require.Equal(t, uint64(0), run.LastUsageSequence)
		require.Equal(t, testUOR(0), run.ChargedUor)
		require.Equal(t, creatorBefore, testBalance(t, f, creator))
		require.Equal(t, payeeBefore, testBalance(t, f, tokenPayee))
		require.Equal(t, sendCallsBefore, f.bank.sendCalls)
	})
}
