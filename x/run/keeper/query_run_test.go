package keeper_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	"orchain/x/run/types"
)

func TestRunQueriesReturnAuthorizationBoundPriceSnapshots(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	queryServer := keeper.NewQueryServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	f.registry.agents[2] = validFixedAgent(t, 2, 3, 20, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	authorizationID := createRunAuthorization(t, f, msgServer, creator, 100)

	firstResponse, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://first",
	})
	require.NoError(t, err)
	secondResponse, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: creator, AgentId: 2, InputHash: testInputHash, InputUri: "ipfs://second",
	})
	require.NoError(t, err)
	thirdResponse, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://third",
	})
	require.NoError(t, err)

	byID, err := queryServer.Run(f.ctx, &types.QueryRunRequest{RunId: firstResponse.RunId})
	require.NoError(t, err)
	require.True(t, byID.Run.PriceUor.Equal(testUOR(10)))
	require.Equal(t, authorizationID, byID.Run.AuthorizationId)
	require.Equal(t, testAddress(t, 2), byID.Run.Payee)

	byCreator, err := queryServer.RunsByCreator(f.ctx, &types.QueryRunsByCreatorRequest{Creator: creator})
	require.NoError(t, err)
	require.Len(t, byCreator.Runs, 3)

	byTarget, err := queryServer.RunsByTarget(f.ctx, &types.QueryRunsByTargetRequest{
		RunType: types.RunTypeAgent, TargetId: 2,
	})
	require.NoError(t, err)
	require.Len(t, byTarget.Runs, 1)
	require.Equal(t, secondResponse.RunId, byTarget.Runs[0].RunId)

	recent, err := queryServer.RecentRuns(f.ctx, &types.QueryRecentRunsRequest{})
	require.NoError(t, err)
	require.Equal(
		t,
		[]uint64{thirdResponse.RunId, secondResponse.RunId, firstResponse.RunId},
		[]uint64{recent.Runs[0].RunId, recent.Runs[1].RunId, recent.Runs[2].RunId},
	)
}

func TestRunQueryRejectsBrokenDirectChargeAccounting(t *testing.T) {
	f := initFixture(t)
	queryServer := keeper.NewQueryServerImpl(f.keeper)
	run := validRunGenesisState(t, testAddress(t, 1), testAddress(t, 2)).Runs[0]
	run.ChargedUor = testUOR(9)
	require.NoError(t, f.keeper.SetRun(f.ctx, run))

	// Fixed 完成态只能按价格快照收费；查询不能把手工篡改后的金额
	// 当成普通历史记录暴露给前端，否则读模型会接受不可审计账单。
	_, err := queryServer.Run(f.ctx, &types.QueryRunRequest{RunId: 1})
	require.Error(t, err)
	require.True(t, types.ErrInternal.Is(err))
}

func TestRunQueryRejectsInvalidStoredTimestamps(t *testing.T) {
	f := initFixture(t)
	queryServer := keeper.NewQueryServerImpl(f.keeper)
	run := validRunGenesisState(t, testAddress(t, 1), testAddress(t, 2)).Runs[0]
	run.CreatedAt = 200
	run.UpdatedAt = 199
	require.NoError(t, f.keeper.SetRun(f.ctx, run))

	// updated_at 早于 created_at 不可能由合法状态机产生，查询必须按内部状态损坏返回。
	_, err := queryServer.Run(f.ctx, &types.QueryRunRequest{RunId: 1})
	require.Error(t, err)
	require.True(t, types.ErrInternal.Is(err))
}

func TestRunsByCreatorOffsetCountsOnlyMatchingRecords(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	queryServer := keeper.NewQueryServerImpl(f.keeper)
	otherCreator := testAddress(t, 1)
	targetCreator := testAddress(t, 3)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, otherCreator, 100)
	setTestBalance(t, f, targetCreator, 100)
	createRunAuthorization(t, f, msgServer, otherCreator, 100)
	createRunAuthorization(t, f, msgServer, targetCreator, 100)

	firstOther, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: otherCreator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://other",
	})
	require.NoError(t, err)
	firstTarget, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: targetCreator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://target-1",
	})
	require.NoError(t, err)
	secondTarget, err := msgServer.CreateAgentRun(f.ctx, &types.MsgCreateAgentRun{
		Creator: targetCreator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://target-2",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), firstOther.RunId)

	response, err := queryServer.RunsByCreator(f.ctx, &types.QueryRunsByCreatorRequest{
		Creator: targetCreator,
		Pagination: &query.PageRequest{
			Offset: 1, Limit: 1, CountTotal: true,
		},
	})
	require.NoError(t, err)
	// offset 跳过的是第一条匹配 creator 的记录，不能先消耗无关全局 Run。
	require.Equal(t, []uint64{secondTarget.RunId}, []uint64{response.Runs[0].RunId})
	require.Equal(t, firstTarget.RunId+1, secondTarget.RunId)
	require.Equal(t, uint64(2), response.Pagination.Total)
}

func TestRunAndAuthorizationChargeQueriesReturnSameAuditFacts(t *testing.T) {
	f, msgServer, _, runID := setupRunningTokenRun(t, 100, 100)
	run, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	_, err = msgServer.RecordRunUsage(f.ctx, &types.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1, ResultHash: testResultHash,
	})
	require.NoError(t, err)
	queryServer := keeper.NewQueryServerImpl(f.keeper)

	byRun, err := queryServer.RunCharges(f.ctx, &types.QueryRunChargesRequest{RunId: runID})
	require.NoError(t, err)
	byAuthorization, err := queryServer.RunAuthorizationCharges(
		f.ctx,
		&types.QueryRunAuthorizationChargesRequest{AuthorizationId: run.AuthorizationId},
	)
	require.NoError(t, err)
	require.Len(t, byRun.Charges, 1)
	require.Len(t, byAuthorization.Charges, 1)
	// 两个分页入口必须指向同一主流水，而不是各自维护可能漂移的金额副本。
	require.EqualExportedValues(t, byRun.Charges[0], byAuthorization.Charges[0])
}
