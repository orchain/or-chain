package keeper_test

import (
	"math"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"orchain/x/registry/types"

	"github.com/stretchr/testify/require"
)

func TestGenesis(t *testing.T) {
	owner := testAddress(t, 1)
	genesisState := validRegistryGenesisState(owner)

	f := initFixture(t)
	err := f.keeper.InitGenesis(f.ctx, genesisState)
	require.NoError(t, err)
	got, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.NotNil(t, got)

	require.EqualExportedValues(t, genesisState.Params, got.Params)
	require.EqualExportedValues(t, genesisState.Agents, got.Agents)
	require.EqualExportedValues(t, genesisState.Workflows, got.Workflows)
	require.Equal(t, genesisState.NextAgentId, got.NextAgentId)
	require.Equal(t, genesisState.NextWorkflowId, got.NextWorkflowId)
}

func TestInitGenesisCanonicalizesRegistryOwners(t *testing.T) {
	canonicalOwner := testAddress(t, 1)
	genesisState := validRegistryGenesisState(strings.ToUpper(canonicalOwner))
	f := initFixture(t)

	err := f.keeper.InitGenesis(f.ctx, genesisState)

	require.NoError(t, err)
	agent, err := f.keeper.GetAgent(f.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, canonicalOwner, agent.Owner)
	workflow, err := f.keeper.GetWorkflow(f.ctx, 1)
	require.NoError(t, err)
	// 手工 genesis 允许合法的大写 Bech32 输入，但落库必须统一 canonical，保证 EVM caller、owner 查询与权限比较一致。
	require.Equal(t, canonicalOwner, workflow.Owner)
}

func TestInitGenesisRejectsNonEVMRegistryOwners(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*types.GenesisState, string)
	}{
		{
			name: "agent owner",
			mutate: func(genesis *types.GenesisState, owner string) {
				genesis.Agents[0].Owner = owner
			},
		},
		{
			name: "workflow owner",
			mutate: func(genesis *types.GenesisState, owner string) {
				genesis.Workflows[0].Owner = owner
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			canonicalOwner := testAddress(t, 1)
			genesisState := validRegistryGenesisState(canonicalOwner)
			// Genesis 同样是共识状态入口；即使 19-byte Bech32 能被 Cosmos codec 解码，也不能导入 EVM Registry owner。
			tc.mutate(&genesisState, testAddressWithLength(t, 9, 19))
			f := initFixture(t)

			err := f.keeper.InitGenesis(f.ctx, genesisState)

			require.ErrorContains(t, err, "20 bytes")
			require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM genesis owner should be invalid: %v", err)
		})
	}
}

func TestInitGenesisRejectsZeroRegistryOwners(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*types.GenesisState, string)
	}{
		{name: "agent owner", mutate: func(state *types.GenesisState, owner string) { state.Agents[0].Owner = owner }},
		{name: "workflow owner", mutate: func(state *types.GenesisState, owner string) { state.Workflows[0].Owner = owner }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			genesisState := validRegistryGenesisState(testAddress(t, 1))
			// Genesis 绕过 MsgServer 直接写 owner，因此必须复用同一“20 字节且非零”可签名账户不变量。
			tc.mutate(&genesisState, testAddress(t, 0))
			f := initFixture(t)

			err := f.keeper.InitGenesis(f.ctx, genesisState)

			require.ErrorContains(t, err, "zero")
			require.True(t, types.ErrInvalidRequest.Is(err), "zero genesis owner should be invalid request: %v", err)
		})
	}
}

func TestValidateGenesisRejectsMissingRegistryNextIDs(t *testing.T) {
	state := validRegistryGenesisState(testAddress(t, 1))
	state.NextAgentId = 0
	state.NextWorkflowId = 0
	f := initFixture(t)

	// 重置链发布要求 Genesis 显式携带两个发号序列；
	// 如果 CLI 校验仍自动推导，运行期就无法把缺失序列明确视为状态损坏。
	err := f.keeper.ValidateGenesis(state)
	require.ErrorContains(t, err, "next_agent_id")
	require.True(t, types.ErrInvalidRequest.Is(err), "missing Registry next ids should be invalid genesis: %v", err)
}

func TestValidateGenesisClassifiesRegistryNextIDExhaustionAsOverflow(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{
			name: "显式 next_agent_id 使用耗尽哨兵",
			mutate: func(state *types.GenesisState) {
				state.NextAgentId = math.MaxUint64
			},
		},
		{
			name: "显式 next_workflow_id 使用耗尽哨兵",
			mutate: func(state *types.GenesisState) {
				state.NextWorkflowId = math.MaxUint64
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			state := validRegistryGenesisState(testAddress(t, 1))
			testCase.mutate(&state)
			f := initFixture(t)

			// MaxUint64 表示自增序列已无下一个正整数；必须在加一前返回 ErrOverflow，不能先回绕为 0 再误报普通参数错误。
			err := f.keeper.ValidateGenesis(state)

			require.Error(t, err)
			require.True(t, types.ErrOverflow.Is(err), "耗尽的 Registry next_id 应归类为 overflow: %v", err)
		})
	}
}

func TestExportGenesisCanonicalizesLegacyRegistryOwners(t *testing.T) {
	canonicalOwner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       strings.ToUpper(canonicalOwner),
		Name:        "Legacy Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1,
		Owner:      strings.ToUpper(canonicalOwner),
		Name:       "Legacy Workflow",
		PriceUor:   testUOR(60),
		StepCount:  2,
		Status:     types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, 2))
	require.NoError(t, f.keeper.NextWorkflowID.Set(f.ctx, 2))

	exported, err := f.keeper.ExportGenesis(f.ctx)

	require.NoError(t, err)
	require.Len(t, exported.Agents, 1)
	require.Len(t, exported.Workflows, 1)
	// 导出是迁移/重启边界，旧状态中的大小写别名应在文件中收敛为唯一 canonical owner。
	require.Equal(t, canonicalOwner, exported.Agents[0].Owner)
	require.Equal(t, canonicalOwner, exported.Workflows[0].Owner)
}

func TestExportGenesisRejectsMissingNextAgentID(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     math.MaxUint64,
		Owner:       owner,
		Name:        "Overflow Agent",
		AgentType:   "text",
		PriceUor:    testUOR(1),
		Status:      types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextAgentID.Remove(f.ctx))

	_, err := f.keeper.ExportGenesis(f.ctx)

	// 导出不再扫描 Agent 主表推导缺失序列；无论最大主键是多少，缺失都按状态不完整直接失败。
	require.ErrorContains(t, err, "not found")
}

func TestExportGenesisRejectsMissingNextWorkflowID(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: math.MaxUint64,
		Owner:      owner,
		Name:       "Overflow Workflow",
		PriceUor:   testUOR(1),
		StepCount:  1,
		Status:     types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextWorkflowID.Remove(f.ctx))

	_, err := f.keeper.ExportGenesis(f.ctx)

	// Workflow 导出同样要求显式序列，不再承担旧状态 max+1 修复职责。
	require.ErrorContains(t, err, "not found")
}

func TestExportGenesisRejectsCorruptedNextAgentID(t *testing.T) {
	f := initFixture(t)
	// next_agent_id 的 key 存在但值无法按 uint64 解码，属于状态损坏；
	// ExportGenesis 不能把它当成旧 genesis 缺字段后自动推导。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextAgentIDKey.Bytes(), []byte("bad-next-agent-id"))

	got, err := f.keeper.ExportGenesis(f.ctx)

	require.Error(t, err)
	require.Nil(t, got)
}

func TestExportGenesisRejectsCorruptedNextWorkflowID(t *testing.T) {
	f := initFixture(t)
	// workflow 自增序列损坏时同样必须暴露错误，避免导出的 genesis 覆盖真实发号进度。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextWorkflowIDKey.Bytes(), []byte("bad-next-workflow-id"))

	got, err := f.keeper.ExportGenesis(f.ctx)

	require.Error(t, err)
	require.Nil(t, got)
}

func TestExportGenesisRejectsMismatchedRegistryIDs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fixture, string)
		want  string
	}{
		{
			name: "agent id mismatch",
			setup: func(f *fixture, owner string) {
				require.NoError(t, f.keeper.Agents.Set(f.ctx, 1, types.Agent{BillingMode: types.AgentBillingModeFixed, AgentId: 2, Owner: owner, Name: "Agent", AgentType: "text", PriceUor: testUOR(1), Status: types.RegistryStatusActive}))
			},
			want: "agent_id",
		},
		{
			name: "workflow id mismatch",
			setup: func(f *fixture, owner string) {
				require.NoError(t, f.keeper.Workflows.Set(f.ctx, 1, types.Workflow{WorkflowId: 2, Owner: owner, Name: "Workflow", PriceUor: testUOR(1), StepCount: 1, Status: types.RegistryStatusActive}))
			},
			want: "workflow_id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := testAddress(t, 1)
			f := initFixture(t)
			tc.setup(f, owner)

			_, err := f.keeper.ExportGenesis(f.ctx)

			require.ErrorContains(t, err, tc.want)
			// Registry 导出的目录状态必须保持 key/value 主键一致，否则重启后目录项会漂移。
			require.True(t, types.ErrInternal.Is(err), "mismatched Registry export state should use Registry internal error: %v", err)
		})
	}
}

func TestExportGenesisRejectsInvalidRegistryBusinessState(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       owner,
		Name:        "Broken Agent",
		AgentType:   "text",
		// fixed Agent 的 price_uor 必须为正；导出阶段不能把旧状态中的坏计费目录项写进 genesis。
		PriceUor: testUOR(0),
		Status:   types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "price_uor")
	require.True(t, types.ErrInternal.Is(err), "invalid exported Registry business state should use Registry internal error: %v", err)
}

func TestExportGenesisRejectsInvalidStoredAgentType(t *testing.T) {
	owner := testAddress(t, 1)
	f := initFixture(t)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       owner,
		Name:        "Unclassified Agent",
		// 导出的 genesis 会重新作为链上目录源数据使用，不能携带无法分类的 Agent。
		AgentType: "",
		PriceUor:  testUOR(1),
		Status:    types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "agent_type")
	require.True(t, types.ErrInternal.Is(err), "invalid exported agent_type should use Registry internal error: %v", err)
}

func TestExportGenesisRejectsInvalidStoredRegistryAddress(t *testing.T) {
	f := initFixture(t)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		// 导出文件会被 InitGenesis 重新解析，不能把不可解码的 owner 地址带出去。
		Owner:     "invalid-owner",
		Name:      "Broken Owner Agent",
		AgentType: "text",
		PriceUor:  testUOR(1),
		Status:    types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, 2))

	_, err := f.keeper.ExportGenesis(f.ctx)

	require.ErrorContains(t, err, "agent owner")
	require.True(t, types.ErrInternal.Is(err), "invalid exported Registry owner should use Registry internal error: %v", err)
}

func TestInitGenesisRejectsInvalidState(t *testing.T) {
	owner := testAddress(t, 1)
	tests := []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{
			name: "token billing agent requires usage rates",
			mutate: func(state *types.GenesisState) {
				// 直接导入 genesis 也不能绕过 token 计费参数校验，否则创建 Run 时才会失败。
				state.Agents[0].PriceUor = testUOR(0)
				state.Agents[0].BillingMode = types.AgentBillingModeToken
				state.Agents[0].BaseUor = testUOR(1)
				state.Agents[0].InputTokenRateUor = testUOR(0)
				state.Agents[0].OutputTokenRateUor = testUOR(1)
				state.Agents[0].TokenRateUnit = 1000
			},
		},
		{
			name: "agent type cannot be empty",
			mutate: func(state *types.GenesisState) {
				// InitGenesis 是直接导入状态的入口，必须拒绝绕过 RegisterAgent 的空 agent_type。
				state.Agents[0].AgentType = " "
			},
		},
		{
			name: "workflow price must be positive",
			mutate: func(state *types.GenesisState) {
				state.Workflows[0].PriceUor = testUOR(0)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			genesisState := validRegistryGenesisState(owner)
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
	genesisState := validRegistryGenesisState(owner)
	genesisState.Params.MaxAgentNameLength = types.DefaultParams().MaxAgentNameLength + 1
	// Agent 已经合法，如果 Workflow owner 在 keeper 地址校验阶段失败，
	// InitGenesis 也不能把前面的 Agent 或新 Params 留在状态库里。
	genesisState.Workflows[0].Owner = "invalid-workflow-owner"

	f := initFixture(t)
	err := f.keeper.InitGenesis(f.ctx, genesisState)

	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid genesis error, got %v", err)
	params, paramsErr := f.keeper.Params.Get(f.ctx)
	require.NoError(t, paramsErr)
	require.Equal(t, types.DefaultParams(), params)
	_, agentErr := f.keeper.GetAgent(f.ctx, genesisState.Agents[0].AgentId)
	require.Error(t, agentErr)
	require.True(t, types.ErrAgentNotFound.Is(agentErr), "expected agent to remain absent, got %v", agentErr)
}

func validRegistryGenesisState(owner string) types.GenesisState {
	return types.GenesisState{
		Params: types.DefaultParams(),
		Agents: []types.Agent{
			{
				BillingMode:        types.AgentBillingModeFixed,
				AgentId:            1,
				Owner:              owner,
				Name:               "Visionary X",
				Summary:            "用于图像理解的演示 Agent",
				AgentType:          "vision",
				CoverUri:           "ipfs://agent-cover",
				PriceUor:           testUOR(25),
				BaseUor:            testUOR(0),
				InputTokenRateUor:  testUOR(0),
				OutputTokenRateUor: testUOR(0),
				Status:             types.RegistryStatusActive,
				MetadataUri:        "ipfs://agent-meta",
				CreatedAt:          100,
				UpdatedAt:          100,
			},
		},
		Workflows: []types.Workflow{
			{
				WorkflowId:  1,
				Owner:       owner,
				Name:        "Short Video",
				Summary:     "短视频工作流",
				PriceUor:    testUOR(60),
				StepCount:   4,
				Status:      types.RegistryStatusActive,
				MetadataUri: "ipfs://workflow-meta",
				CreatedAt:   100,
				UpdatedAt:   100,
			},
		},
		NextAgentId:    2,
		NextWorkflowId: 2,
	}
}
