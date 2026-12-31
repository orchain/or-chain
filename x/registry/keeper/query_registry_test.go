package keeper_test

import (
	"strings"
	"testing"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestQueryAgentsAndAgentsByOwner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	qs := keeper.NewQueryServerImpl(f.keeper)
	ownerA := testAddress(t, 1)
	ownerB := testAddress(t, 2)

	first, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     ownerA,
		Name:        "Visionary X",
		AgentType:   "vision",
		PriceUor:    testUOR(25),
	})
	require.NoError(t, err)
	second, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     ownerB,
		Name:        "Logic Core",
		AgentType:   "logic",
		PriceUor:    testUOR(35),
	})
	require.NoError(t, err)

	detail, err := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: first.AgentId})
	require.NoError(t, err)
	require.Equal(t, "Visionary X", detail.Agent.Name)

	list, err := qs.Agents(f.ctx, &types.QueryAgentsRequest{
		Pagination: &query.PageRequest{Limit: 1, CountTotal: true},
	})
	require.NoError(t, err)
	require.Len(t, list.Agents, 1)
	require.Equal(t, first.AgentId, list.Agents[0].AgentId)
	require.Equal(t, uint64(2), list.Pagination.Total)

	byOwner, err := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{Owner: ownerB})
	require.NoError(t, err)
	require.Len(t, byOwner.Agents, 1)
	require.Equal(t, second.AgentId, byOwner.Agents[0].AgentId)
}

func TestQueryAgentsByOwnerOffsetCountsFilteredRecords(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	qs := keeper.NewQueryServerImpl(f.keeper)
	ownerA := testAddress(t, 1)
	ownerB := testAddress(t, 2)

	// 第 1 条故意属于其他 owner。offset=1 应跳过 ownerB 的第 1 条匹配记录，
	// 不能先跳过全表第 1 条再过滤；后者会重复返回 ownerB 的第 1 条并把 total 算成 3。
	for index, owner := range []string{ownerA, ownerB, ownerB} {
		_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
			BillingMode: types.AgentBillingModeFixed,
			Creator:     owner,
			Name:        "Agent " + string(rune('A'+index)),
			AgentType:   "text",
			PriceUor:    testUOR(25),
		})
		require.NoError(t, err)
	}

	page, err := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{
		Owner: ownerB,
		Pagination: &query.PageRequest{
			Offset:     1,
			Limit:      1,
			CountTotal: true,
		},
	})

	require.NoError(t, err)
	require.Len(t, page.Agents, 1)
	require.Equal(t, uint64(3), page.Agents[0].AgentId)
	require.Equal(t, uint64(2), page.Pagination.Total)
}

func TestQueryAgentsByOwnerOffsetNextKeyContinuesAfterFilteredPage(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	qs := keeper.NewQueryServerImpl(f.keeper)
	ownerA := testAddress(t, 1)
	ownerB := testAddress(t, 2)
	for index, owner := range []string{ownerA, ownerB, ownerB, ownerB} {
		_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
			BillingMode: types.AgentBillingModeFixed,
			Creator:     owner, Name: "Paged Agent " + string(rune('A'+index)), AgentType: "text", PriceUor: testUOR(25),
		})
		require.NoError(t, err)
	}

	firstPage, err := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{
		Owner: ownerB, Pagination: &query.PageRequest{Offset: 1, Limit: 1},
	})
	require.NoError(t, err)
	require.Len(t, firstPage.Agents, 1)
	require.Equal(t, uint64(3), firstPage.Agents[0].AgentId)
	require.NotEmpty(t, firstPage.Pagination.NextKey)

	secondPage, err := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{
		Owner: ownerB, Pagination: &query.PageRequest{Key: firstPage.Pagination.NextKey, Limit: 1},
	})
	require.NoError(t, err)
	require.Len(t, secondPage.Agents, 1)
	// offset 页返回的 next_key 必须指向下一条 owner 匹配记录，key 续页不能重复 ID=3 或跳过 ID=4。
	require.Equal(t, uint64(4), secondPage.Agents[0].AgentId)
}

func TestQueryRegistryByOwnerRejectsNonEVMAddressLength(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	nonEVMOwner := testAddressWithLength(t, 9, 19)

	_, agentErr := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{Owner: nonEVMOwner})
	_, workflowErr := qs.WorkflowsByOwner(f.ctx, &types.QueryWorkflowsByOwnerRequest{Owner: nonEVMOwner})

	// owner 筛选与写入使用同一 EVM 20-byte 身份语义，不能让变长 Bech32 只在查询路径被当成合法账户。
	require.ErrorContains(t, agentErr, "20 bytes")
	require.True(t, types.ErrInvalidRequest.Is(agentErr), "invalid Agent owner filter should be invalid request: %v", agentErr)
	require.ErrorContains(t, workflowErr, "20 bytes")
	require.True(t, types.ErrInvalidRequest.Is(workflowErr), "invalid Workflow owner filter should be invalid request: %v", workflowErr)
}

func TestQueryRegistryByOwnerRejectsZeroAddress(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	zeroOwner := testAddress(t, 0)

	_, agentErr := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{Owner: zeroOwner})
	_, workflowErr := qs.WorkflowsByOwner(f.ctx, &types.QueryWorkflowsByOwnerRequest{Owner: zeroOwner})

	// 查询 owner 与写入 owner 必须共享同一账户语义，零地址不能在只读路径伪装成一个可筛选身份。
	require.ErrorContains(t, agentErr, "zero")
	require.True(t, types.ErrInvalidRequest.Is(agentErr), "zero Agent owner filter should be invalid request: %v", agentErr)
	require.ErrorContains(t, workflowErr, "zero")
	require.True(t, types.ErrInvalidRequest.Is(workflowErr), "zero Workflow owner filter should be invalid request: %v", workflowErr)
}

func TestQueryAgentsByOwnerUsesAddressBytesInsteadOfBech32Case(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	canonicalOwner := testAddress(t, 1)

	// Bech32 允许全大写编码且解码为同一账户 bytes；这里模拟旧 genesis/旧写路径保存的大写 owner。
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       strings.ToUpper(canonicalOwner),
		Name:        "Legacy Owner Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))

	page, err := qs.AgentsByOwner(f.ctx, &types.QueryAgentsByOwnerRequest{Owner: canonicalOwner})

	require.NoError(t, err)
	require.Len(t, page.Agents, 1)
	require.Equal(t, uint64(1), page.Agents[0].AgentId)
}

func TestQueryAgentRejectsZeroID(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	_, err := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 0})

	// 0 在 Registry 主键体系中不是合法 ID，查询层应返回参数错误而不是 not found。
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid request error, got %v", err)
}

func TestQueryAgentReturnsDecodeErrorForCorruptedAgent(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	rawKey, err := collections.EncodeKeyWithPrefix(types.AgentsKey, f.keeper.Agents.KeyCodec(), uint64(1))
	require.NoError(t, err)
	// 直接写入真实 Agent 主表 key，模拟节点状态里存在无法按 Agent protobuf 解码的坏数据。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(rawKey, []byte("not-a-valid-agent"))

	_, err = qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})

	require.Error(t, err)
	require.False(t, types.ErrAgentNotFound.Is(err), "decode errors must not be reported as agent not found")
}

func TestQueryAgentRejectsInvalidStoredAgentFieldsAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		// 查询接口是前端目录同步入口，不能把不可导入/不可授权的坏 owner 当作正常 Agent 返回。
		Owner:     "invalid-owner",
		Name:      "Corrupted Owner Agent",
		AgentType: "text",
		PriceUor:  testUOR(25),
		Status:    types.RegistryStatusActive,
	}))

	_, err := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})

	require.ErrorContains(t, err, "agent owner")
	require.True(t, types.ErrInternal.Is(err), "invalid stored Agent fields should use Registry internal error: %v", err)
}

func TestQueryRegistryRejectsZeroStoredOwnersAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	zeroOwner := testAddress(t, 0)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1, Owner: zeroOwner, Name: "Zero Owner Agent", AgentType: "text", PriceUor: testUOR(25), Status: types.RegistryStatusActive,
	}))
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1, Owner: zeroOwner, Name: "Zero Owner Workflow", PriceUor: testUOR(60), StepCount: 2, Status: types.RegistryStatusActive,
	}))

	_, agentErr := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})
	_, workflowErr := qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: 1})

	// 历史坏状态中的零 owner 不是当前请求参数错误，而是不可授权、不可安全付款的共识状态损坏。
	require.ErrorContains(t, agentErr, "zero")
	require.True(t, types.ErrInternal.Is(agentErr), "zero stored Agent owner should be internal error: %v", agentErr)
	require.ErrorContains(t, workflowErr, "zero")
	require.True(t, types.ErrInternal.Is(workflowErr), "zero stored Workflow owner should be internal error: %v", workflowErr)
}

func TestQueryAgentRejectsInvalidStoredAgentTypeAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       owner,
		Name:        "Unclassified Agent",
		// agent_type 驱动目录分类、模型展示和前端筛选，查询层不能输出空分类的坏存量 Agent。
		AgentType: "",
		PriceUor:  testUOR(25),
		Status:    types.RegistryStatusActive,
	}))

	_, err := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})

	require.ErrorContains(t, err, "agent_type")
	require.True(t, types.ErrInternal.Is(err), "invalid stored agent_type should use Registry internal error: %v", err)
}

func TestQueryRegistryRejectsInvalidStoredUTF8AsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	invalidUTF8 := string([]byte{0xff})
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1, Owner: owner, Name: "Stored Agent", AgentType: "text", PriceUor: testUOR(25), Status: types.RegistryStatusActive, MetadataUri: invalidUTF8,
	}))
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1, Owner: owner, Name: "Stored Workflow", PriceUor: testUOR(60), StepCount: 2, Status: types.RegistryStatusActive, MetadataUri: invalidUTF8,
	}))

	_, agentErr := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})
	_, workflowErr := qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: 1})

	// 查询是前端 JSON 同步入口；若旧状态已含非法 UTF-8，必须报内部状态错误，不能返回被隐式替换的字符串。
	require.ErrorContains(t, agentErr, "UTF-8")
	require.True(t, types.ErrInternal.Is(agentErr), "invalid stored Agent UTF-8 should be internal: %v", agentErr)
	require.ErrorContains(t, workflowErr, "UTF-8")
	require.True(t, types.ErrInternal.Is(workflowErr), "invalid stored Workflow UTF-8 should be internal: %v", workflowErr)
}

func TestQueryRegistryRejectsInvalidStoredTimestampsAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1, Owner: owner, Name: "Time Agent", AgentType: "text", PriceUor: testUOR(25), Status: types.RegistryStatusActive,
		CreatedAt: -1, UpdatedAt: 0,
	}))
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1, Owner: owner, Name: "Time Workflow", PriceUor: testUOR(60), StepCount: 2, Status: types.RegistryStatusActive,
		CreatedAt: 200, UpdatedAt: 100,
	}))

	_, agentErr := qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: 1})
	_, workflowErr := qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: 1})

	// Registry 时间用于审计与缓存刷新；负创建时间或 updated_at 早于 created_at 都不能作为正常目录返回。
	require.ErrorContains(t, agentErr, "timestamps")
	require.True(t, types.ErrInternal.Is(agentErr), "invalid stored Agent timestamps should be internal: %v", agentErr)
	require.ErrorContains(t, workflowErr, "timestamps")
	require.True(t, types.ErrInternal.Is(workflowErr), "invalid stored Workflow timestamps should be internal: %v", workflowErr)
}

func TestQueryAgentsRejectMismatchedStoredAgentIDAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.Agents.Set(f.ctx, 1, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     2,
		Owner:       owner,
		Name:        "Corrupted Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))

	_, err := qs.Agents(f.ctx, &types.QueryAgentsRequest{})

	require.ErrorContains(t, err, "agent_id")
	// Agent 列表用于前端同步目录；key/value 主键不一致不能被分页查询当成正常目录项返回。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored agent id in list should use Registry internal error: %v", err)
}

func TestQueryAgentsRejectInvalidStoredAgentTypeAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       owner,
		Name:        "Unclassified Agent",
		// 分页列表是前端同步目录的主入口，不能绕过详情查询的 agent_type 存量校验。
		AgentType: " ",
		PriceUor:  testUOR(25),
		Status:    types.RegistryStatusActive,
	}))

	_, err := qs.Agents(f.ctx, &types.QueryAgentsRequest{})

	require.ErrorContains(t, err, "agent_type")
	require.True(t, types.ErrInternal.Is(err), "invalid stored agent_type in list should use Registry internal error: %v", err)
}

func TestQueryWorkflowsAndWorkflowsByOwner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	qs := keeper.NewQueryServerImpl(f.keeper)
	ownerA := testAddress(t, 1)
	ownerB := testAddress(t, 2)

	first, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   ownerA,
		Name:      "Short Video",
		PriceUor:  testUOR(60),
		StepCount: 4,
	})
	require.NoError(t, err)
	second, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   ownerB,
		Name:      "Research Brief",
		PriceUor:  testUOR(80),
		StepCount: 3,
	})
	require.NoError(t, err)

	detail, err := qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: first.WorkflowId})
	require.NoError(t, err)
	require.Equal(t, "Short Video", detail.Workflow.Name)

	list, err := qs.Workflows(f.ctx, &types.QueryWorkflowsRequest{
		Pagination: &query.PageRequest{Limit: 1, CountTotal: true},
	})
	require.NoError(t, err)
	require.Len(t, list.Workflows, 1)
	require.Equal(t, first.WorkflowId, list.Workflows[0].WorkflowId)
	require.Equal(t, uint64(2), list.Pagination.Total)

	byOwner, err := qs.WorkflowsByOwner(f.ctx, &types.QueryWorkflowsByOwnerRequest{Owner: ownerB})
	require.NoError(t, err)
	require.Len(t, byOwner.Workflows, 1)
	require.Equal(t, second.WorkflowId, byOwner.Workflows[0].WorkflowId)
}

func TestQueryWorkflowsByOwnerOffsetCountsFilteredRecords(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	qs := keeper.NewQueryServerImpl(f.keeper)
	ownerA := testAddress(t, 1)
	ownerB := testAddress(t, 2)

	// Workflow owner 过滤必须与 Agent 使用相同的“先过滤、后 offset”语义，total 也只能统计匹配 owner 的记录。
	for index, owner := range []string{ownerA, ownerB, ownerB} {
		_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
			Creator:   owner,
			Name:      "Workflow " + string(rune('A'+index)),
			PriceUor:  testUOR(60),
			StepCount: 2,
		})
		require.NoError(t, err)
	}

	page, err := qs.WorkflowsByOwner(f.ctx, &types.QueryWorkflowsByOwnerRequest{
		Owner: ownerB,
		Pagination: &query.PageRequest{
			Offset:     1,
			Limit:      1,
			CountTotal: true,
		},
	})

	require.NoError(t, err)
	require.Len(t, page.Workflows, 1)
	require.Equal(t, uint64(3), page.Workflows[0].WorkflowId)
	require.Equal(t, uint64(2), page.Pagination.Total)
}

func TestQueryWorkflowsByOwnerUsesAddressBytesInsteadOfBech32Case(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	canonicalOwner := testAddress(t, 1)

	// 旧 Workflow owner 即使使用合法的大写 Bech32，按 canonical 小写地址查询也必须命中同一底层账户。
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1,
		Owner:      strings.ToUpper(canonicalOwner),
		Name:       "Legacy Owner Workflow",
		PriceUor:   testUOR(60),
		StepCount:  2,
		Status:     types.RegistryStatusActive,
	}))

	page, err := qs.WorkflowsByOwner(f.ctx, &types.QueryWorkflowsByOwnerRequest{Owner: canonicalOwner})

	require.NoError(t, err)
	require.Len(t, page.Workflows, 1)
	require.Equal(t, uint64(1), page.Workflows[0].WorkflowId)
}

func TestQueryWorkflowRejectsZeroID(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	_, err := qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: 0})

	// Workflow 详情查询也要和 Msg/Genesis 一样把 0 识别为非法主键。
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid request error, got %v", err)
}

func TestQueryWorkflowReturnsDecodeErrorForCorruptedWorkflow(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	rawKey, err := collections.EncodeKeyWithPrefix(types.WorkflowsKey, f.keeper.Workflows.KeyCodec(), uint64(1))
	require.NoError(t, err)
	// Workflow 主表坏字节属于节点状态错误，查询层不能把它吞成 workflow not found。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(rawKey, []byte("not-a-valid-workflow"))

	_, err = qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: 1})

	require.Error(t, err)
	require.False(t, types.ErrWorkflowNotFound.Is(err), "decode errors must not be reported as workflow not found")
}

func TestQueryWorkflowsRejectMismatchedStoredWorkflowIDAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.Workflows.Set(f.ctx, 1, types.Workflow{
		WorkflowId: 2,
		Owner:      owner,
		Name:       "Corrupted Workflow",
		PriceUor:   testUOR(60),
		StepCount:  4,
		Status:     types.RegistryStatusActive,
	}))

	_, err := qs.Workflows(f.ctx, &types.QueryWorkflowsRequest{})

	require.ErrorContains(t, err, "workflow_id")
	// Workflow 分页也必须校验主键一致性，避免 API 输出无法按详情接口回读的目录项。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored workflow id in list should use Registry internal error: %v", err)
}
