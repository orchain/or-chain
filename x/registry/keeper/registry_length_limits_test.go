package keeper_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestRegisterAgentEnforcesExtendedRuneLengthLimits(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	accepted, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     creator,
		Name:        "边界 Agent",
		// 使用多字节中文字符确认限制按 Unicode rune 而不是 UTF-8 字节数计算。
		AgentType:   strings.Repeat("类", 64),
		CoverUri:    strings.Repeat("封", 2048),
		MetadataUri: strings.Repeat("元", 2048),
		PriceUor:    testUOR(25),
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), accepted.AgentId)

	for _, testCase := range []struct {
		name   string
		mutate func(*types.MsgRegisterAgent)
	}{
		{
			name: "agent_type 超限",
			mutate: func(msg *types.MsgRegisterAgent) {
				msg.AgentType = strings.Repeat("类", 65)
			},
		},
		{
			name: "cover_uri 超限",
			mutate: func(msg *types.MsgRegisterAgent) {
				msg.CoverUri = strings.Repeat("封", 2049)
			},
		},
		{
			name: "metadata_uri 超限",
			mutate: func(msg *types.MsgRegisterAgent) {
				msg.MetadataUri = strings.Repeat("元", 2049)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			msg := &types.MsgRegisterAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     creator,
				Name:        "超限 Agent",
				AgentType:   "text",
				PriceUor:    testUOR(25),
			}
			testCase.mutate(msg)

			_, err := ms.RegisterAgent(f.ctx, msg)

			require.ErrorContains(t, err, "length exceeds")
			require.True(t, types.ErrInvalidRequest.Is(err), "超限字段应归类为请求错误: %v", err)
		})
	}

	// 三次失败注册都不能消耗 ID；下一个可用 ID 仍紧跟唯一成功记录。
	nextID, err := f.keeper.NextAgentID.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(2), nextID)
}

func TestUpdateAgentEnforcesExtendedURILimitsWithoutMutation(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*types.MsgUpdateAgent)
	}{
		{
			name: "cover_uri 超限",
			mutate: func(msg *types.MsgUpdateAgent) {
				msg.CoverUri = strings.Repeat("封", 2049)
			},
		},
		{
			name: "metadata_uri 超限",
			mutate: func(msg *types.MsgUpdateAgent) {
				msg.MetadataUri = strings.Repeat("元", 2049)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			creator := testAddress(t, 1)
			registered, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     creator,
				Name:        "原始 Agent",
				AgentType:   "text",
				CoverUri:    "ipfs://old-cover",
				MetadataUri: "ipfs://old-metadata",
				PriceUor:    testUOR(25),
			})
			require.NoError(t, err)
			msg := &types.MsgUpdateAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     creator,
				AgentId:     registered.AgentId,
				Name:        "不应写入的名称",
				CoverUri:    "ipfs://new-cover",
				MetadataUri: "ipfs://new-metadata",
				PriceUor:    testUOR(30),
				Status:      types.RegistryStatusActive,
			}
			testCase.mutate(msg)

			_, err = ms.UpdateAgent(f.ctx, msg)

			require.ErrorContains(t, err, "length exceeds")
			stored, getErr := f.keeper.GetAgent(f.ctx, registered.AgentId)
			require.NoError(t, getErr)
			// 校验必须发生在写状态之前，避免超限 URI 失败时其他字段被部分更新。
			require.Equal(t, "原始 Agent", stored.Name)
			require.Equal(t, "ipfs://old-cover", stored.CoverUri)
			require.Equal(t, "ipfs://old-metadata", stored.MetadataUri)
		})
	}
}

func TestWorkflowMessagesEnforceMetadataRuneLengthLimit(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	registered, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:     creator,
		Name:        "边界 Workflow",
		PriceUor:    testUOR(60),
		StepCount:   2,
		MetadataUri: strings.Repeat("元", 2048),
	})
	require.NoError(t, err)

	_, err = ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:     creator,
		Name:        "超限 Workflow",
		PriceUor:    testUOR(60),
		StepCount:   2,
		MetadataUri: strings.Repeat("元", 2049),
	})
	require.ErrorContains(t, err, "length exceeds")

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:     creator,
		WorkflowId:  registered.WorkflowId,
		Name:        "不应写入的 Workflow",
		PriceUor:    testUOR(90),
		StepCount:   3,
		Status:      types.RegistryStatusActive,
		MetadataUri: strings.Repeat("元", 2049),
	})
	require.ErrorContains(t, err, "length exceeds")

	stored, getErr := f.keeper.GetWorkflow(f.ctx, registered.WorkflowId)
	require.NoError(t, getErr)
	require.Equal(t, "边界 Workflow", stored.Name)
	require.Len(t, []rune(stored.MetadataUri), 2048)
}

func TestRegistryQueriesRejectOversizedStoredExtendedFields(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		store func(f *fixture) error
		query func(f *fixture) error
	}{
		{
			name: "Agent agent_type",
			store: func(f *fixture) error {
				return f.keeper.SetAgent(f.ctx, validStoredAgent(t, strings.Repeat("类", 65), "", ""))
			},
			query: func(f *fixture) error {
				_, err := keeper.NewQueryServerImpl(f.keeper).Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})
				return err
			},
		},
		{
			name: "Agent cover_uri",
			store: func(f *fixture) error {
				return f.keeper.SetAgent(f.ctx, validStoredAgent(t, "text", strings.Repeat("封", 2049), ""))
			},
			query: func(f *fixture) error {
				_, err := keeper.NewQueryServerImpl(f.keeper).Agents(f.ctx, &types.QueryAgentsRequest{})
				return err
			},
		},
		{
			name: "Agent metadata_uri",
			store: func(f *fixture) error {
				return f.keeper.SetAgent(f.ctx, validStoredAgent(t, "text", "", strings.Repeat("元", 2049)))
			},
			query: func(f *fixture) error {
				_, err := keeper.NewQueryServerImpl(f.keeper).Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})
				return err
			},
		},
		{
			name: "Workflow metadata_uri",
			store: func(f *fixture) error {
				return f.keeper.SetWorkflow(f.ctx, types.Workflow{
					WorkflowId:  1,
					Owner:       testAddress(t, 1),
					Name:        "Stored Workflow",
					PriceUor:    testUOR(60),
					StepCount:   2,
					Status:      types.RegistryStatusActive,
					MetadataUri: strings.Repeat("元", 2049),
				})
			},
			query: func(f *fixture) error {
				_, err := keeper.NewQueryServerImpl(f.keeper).Workflows(f.ctx, &types.QueryWorkflowsRequest{})
				return err
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			f := initFixture(t)
			require.NoError(t, testCase.store(f))

			err := testCase.query(f)

			// 直接写库模拟 v2 历史状态；查询不能把不满足当前共识参数的记录继续输出给前端或 Run。
			require.ErrorContains(t, err, "length exceeds")
			require.True(t, types.ErrInternal.Is(err), "存量超限字段应归类为链状态损坏: %v", err)
		})
	}
}

func TestValidateGenesisRejectsOversizedExtendedFields(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{
			name: "Agent agent_type",
			mutate: func(state *types.GenesisState) {
				state.Agents[0].AgentType = strings.Repeat("类", 65)
			},
		},
		{
			name: "Agent cover_uri",
			mutate: func(state *types.GenesisState) {
				state.Agents[0].CoverUri = strings.Repeat("封", 2049)
			},
		},
		{
			name: "Agent metadata_uri",
			mutate: func(state *types.GenesisState) {
				state.Agents[0].MetadataUri = strings.Repeat("元", 2049)
			},
		},
		{
			name: "Workflow metadata_uri",
			mutate: func(state *types.GenesisState) {
				state.Workflows[0].MetadataUri = strings.Repeat("元", 2049)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			f := initFixture(t)
			state := validRegistryGenesisState(testAddress(t, 1))
			testCase.mutate(&state)

			err := f.keeper.ValidateGenesis(state)

			require.ErrorContains(t, err, "length exceeds")
			require.True(t, types.ErrInvalidRequest.Is(err), "坏 Genesis 字段应归类为请求错误: %v", err)
		})
	}
}

func validStoredAgent(t *testing.T, agentType string, coverURI string, metadataURI string) types.Agent {
	t.Helper()
	return types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       testAddress(t, 1),
		Name:        "Stored Agent",
		AgentType:   agentType,
		CoverUri:    coverURI,
		MetadataUri: metadataURI,
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}
}
