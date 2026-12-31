package keeper_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestMsgRegisterWorkflow(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	resp, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:     creator,
		Name:        "Short Video",
		Summary:     "短视频工作流",
		PriceUor:    testUOR(60),
		StepCount:   4,
		MetadataUri: "ipfs://workflow-meta",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), resp.WorkflowId)

	workflow, err := f.keeper.GetWorkflow(f.ctx, resp.WorkflowId)
	require.NoError(t, err)
	require.Equal(t, resp.WorkflowId, workflow.WorkflowId)
	require.Equal(t, creator, workflow.Owner)
	require.Equal(t, "Short Video", workflow.Name)
	require.True(t, workflow.PriceUor.Equal(testUOR(60)))
	require.Equal(t, uint32(4), workflow.StepCount)
	require.Equal(t, types.RegistryStatusActive, workflow.Status)
	require.NotZero(t, workflow.CreatedAt)
	require.Equal(t, workflow.CreatedAt, workflow.UpdatedAt)

	nextID, err := f.keeper.NextWorkflowID.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(2), nextID)
}

func TestMsgRegisterWorkflowCanonicalizesBech32Owner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	canonicalCreator := testAddress(t, 1)

	resp, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		// Workflow 与 Agent 必须共享同一地址规范化口径，避免 owner 查询和 EVM 更新看到两个大小写身份。
		Creator:   strings.ToUpper(canonicalCreator),
		Name:      "Canonical Workflow",
		PriceUor:  testUOR(60),
		StepCount: 2,
	})

	require.NoError(t, err)
	workflow, err := f.keeper.GetWorkflow(f.ctx, resp.WorkflowId)
	require.NoError(t, err)
	require.Equal(t, canonicalCreator, workflow.Owner)
}

func TestMsgRegisterWorkflowRejectsNonEVMAddressLength(t *testing.T) {
	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d bytes", length), func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)

			_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
				// Workflow owner 也会被 EVM caller 更新并作为后续运行收款人，变长 Cosmos 地址不能落库。
				Creator:   testAddressWithLength(t, byte(length), length),
				Name:      "Invalid Address Length Workflow",
				PriceUor:  testUOR(60),
				StepCount: 2,
			})

			require.ErrorContains(t, err, "20 bytes")
			require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM creator should be invalid: %v", err)
			_, workflowErr := f.keeper.GetWorkflow(f.ctx, 1)
			require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
		})
	}
}

func TestMsgRegisterWorkflowRejectsZeroCreator(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		// Workflow owner 会控制更新和收款；全零账户不可签名，不能只因长度为 20 字节就被接受。
		Creator:   testAddress(t, 0),
		Name:      "Zero Owner Workflow",
		PriceUor:  testUOR(60),
		StepCount: 2,
	})

	require.ErrorContains(t, err, "zero")
	require.True(t, types.ErrInvalidRequest.Is(err), "zero creator should be invalid request: %v", err)
	_, workflowErr := f.keeper.GetWorkflow(f.ctx, 1)
	require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
}

func TestMsgRegisterWorkflowRejectsInvalidUTF8Fields(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	for _, tc := range []struct {
		name   string
		mutate func(*types.MsgRegisterWorkflow)
	}{
		{name: "name", mutate: func(msg *types.MsgRegisterWorkflow) { msg.Name = invalidUTF8 }},
		{name: "summary", mutate: func(msg *types.MsgRegisterWorkflow) { msg.Summary = invalidUTF8 }},
		{name: "metadata uri", mutate: func(msg *types.MsgRegisterWorkflow) { msg.MetadataUri = invalidUTF8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			msg := &types.MsgRegisterWorkflow{
				Creator: testAddress(t, 1), Name: "UTF-8 Workflow", Summary: "valid summary", PriceUor: testUOR(60), StepCount: 2, MetadataUri: "ipfs://valid-metadata",
			}
			// Workflow 会通过 EVM precompile 注册，所有 ABI string 都必须在写入 protobuf 状态前验证 UTF-8。
			tc.mutate(msg)

			_, err := ms.RegisterWorkflow(f.ctx, msg)

			require.ErrorContains(t, err, "UTF-8")
			require.True(t, types.ErrInvalidRequest.Is(err), "invalid UTF-8 should be invalid request: %v", err)
			_, workflowErr := f.keeper.GetWorkflow(f.ctx, 1)
			require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
		})
	}
}

func TestMsgUpdateWorkflowRejectsInvalidUTF8MetadataWithoutMutation(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	registered, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator: owner, Name: "Original Workflow", PriceUor: testUOR(60), StepCount: 2, MetadataUri: "ipfs://old-metadata",
	})
	require.NoError(t, err)

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator: owner, WorkflowId: registered.WorkflowId, Name: "Updated Workflow", PriceUor: testUOR(90), StepCount: 3,
		// 更新路径不能绕过注册路径的 UTF-8 边界，否则旧的合法工作流仍可被改成无法稳定 JSON 输出的状态。
		MetadataUri: string([]byte{0xff}), Status: types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "UTF-8")
	workflow, getErr := f.keeper.GetWorkflow(f.ctx, registered.WorkflowId)
	require.NoError(t, getErr)
	require.Equal(t, "Original Workflow", workflow.Name)
	require.Equal(t, "ipfs://old-metadata", workflow.MetadataUri)
	require.True(t, workflow.PriceUor.Equal(testUOR(60)))
}

func TestMsgWorkflowTreatsFormerExecutorAsOrdinaryOwner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := formerRunExecutorTestAddress(t)

	registered, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   owner,
		Name:      "Former Executor Workflow",
		PriceUor:  testUOR(60),
		StepCount: 2,
	})
	require.NoError(t, err)

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    owner,
		WorkflowId: registered.WorkflowId,
		Name:       "Former Executor Workflow Updated",
		PriceUor:   testUOR(90),
		StepCount:  3,
		Status:     types.RegistryStatusActive,
	})
	require.NoError(t, err)
	workflow, err := f.keeper.GetWorkflow(f.ctx, registered.WorkflowId)
	require.NoError(t, err)
	require.Equal(t, owner, workflow.Owner)
	require.Equal(t, "Former Executor Workflow Updated", workflow.Name)
}

func TestMsgRegisterWorkflowRejectsInvalidInput(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "Short Video",
		PriceUor:  testUOR(60),
		StepCount: 0,
	})
	require.ErrorContains(t, err, "step_count")

	_, err = ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "Short Video",
		PriceUor:  testUOR(0),
		StepCount: 4,
	})
	require.ErrorContains(t, err, "price_uor")
}

func TestMsgRegisterWorkflowRejectsIDOverflow(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.NextWorkflowID.Set(f.ctx, math.MaxUint64))

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "Overflow Workflow",
		PriceUor:  testUOR(1),
		StepCount: 1,
	})
	require.ErrorContains(t, err, "overflow")

	nextID, getErr := f.keeper.NextWorkflowID.Get(f.ctx)
	require.NoError(t, getErr)
	require.Equal(t, uint64(math.MaxUint64), nextID)
}

func TestMsgRegisterWorkflowRejectsCorruptedNextWorkflowID(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	// next_workflow_id 解码失败表示自增序列状态损坏，不能按未初始化处理。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextWorkflowIDKey.Bytes(), []byte("bad-next-workflow-id"))

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "Corrupted Sequence Workflow",
		PriceUor:  testUOR(1),
		StepCount: 1,
	})

	require.Error(t, err)
	_, workflowErr := f.keeper.GetWorkflow(f.ctx, 1)
	require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
}

func TestMsgRegisterWorkflowRejectsMissingNextWorkflowID(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.NextWorkflowID.Remove(f.ctx))

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "Missing Sequence Workflow",
		PriceUor:  testUOR(1),
		StepCount: 1,
	})

	// Workflow 发号状态缺失说明链状态不完整，不能在用户交易中 Walk 全表推导；
	// 直接失败可以让每次正常注册始终只承担固定数量的 KV 操作。
	require.ErrorContains(t, err, "next_workflow_id")
	require.True(t, types.ErrInternal.Is(err), "missing next_workflow_id should use Registry internal error: %v", err)
	_, workflowErr := f.keeper.GetWorkflow(f.ctx, 1)
	require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
}

func TestMsgRegisterWorkflowRejectsStaleNextWorkflowIDBeforeOverwrite(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	existingOwner := testAddress(t, 7)
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 6,
		Owner:      existingOwner,
		Name:       "Existing Workflow",
		PriceUor:   testUOR(60),
		StepCount:  4,
		Status:     types.RegistryStatusActive,
		CreatedAt:  100,
		UpdatedAt:  100,
	}))
	// Workflow 主键也是 Run.target_id 的一部分；next_workflow_id 落后时必须拒绝注册，
	// 否则新工作流会覆盖已有工作流并改变历史 Run 的目标解释。
	require.NoError(t, f.keeper.NextWorkflowID.Set(f.ctx, 6))

	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   testAddress(t, 1),
		Name:      "New Workflow",
		PriceUor:  testUOR(80),
		StepCount: 5,
	})

	require.ErrorContains(t, err, "next_workflow_id")
	require.True(t, types.ErrInternal.Is(err), "stale next_workflow_id should use Registry internal error: %v", err)
	workflow, workflowErr := f.keeper.GetWorkflow(f.ctx, 6)
	require.NoError(t, workflowErr)
	require.Equal(t, existingOwner, workflow.Owner)
	require.Equal(t, "Existing Workflow", workflow.Name)
	nextID, nextErr := f.keeper.NextWorkflowID.Get(f.ctx)
	require.NoError(t, nextErr)
	require.Equal(t, uint64(6), nextID)
}

func TestMsgUpdateWorkflow(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	resp, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:     creator,
		Name:        "Short Video",
		Summary:     "旧简介",
		PriceUor:    testUOR(60),
		StepCount:   4,
		MetadataUri: "ipfs://old-workflow",
	})
	require.NoError(t, err)

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:     creator,
		WorkflowId:  resp.WorkflowId,
		Name:        "Short Video Pro",
		Summary:     "新简介",
		PriceUor:    testUOR(90),
		StepCount:   6,
		Status:      types.RegistryStatusDisabled,
		MetadataUri: "ipfs://new-workflow",
	})
	require.NoError(t, err)

	workflow, err := f.keeper.GetWorkflow(f.ctx, resp.WorkflowId)
	require.NoError(t, err)
	require.Equal(t, "Short Video Pro", workflow.Name)
	require.True(t, workflow.PriceUor.Equal(testUOR(90)))
	require.Equal(t, uint32(6), workflow.StepCount)
	require.Equal(t, types.RegistryStatusDisabled, workflow.Status)
	require.Equal(t, "ipfs://new-workflow", workflow.MetadataUri)
	require.GreaterOrEqual(t, workflow.UpdatedAt, workflow.CreatedAt)
}

func TestMsgUpdateWorkflowAuthorizesEquivalentBech32Case(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	canonicalOwner := testAddress(t, 1)

	// 兼容旧状态中的大写 owner，确保 canonical EVM caller 仍能更新自己拥有的 Workflow。
	require.NoError(t, f.keeper.SetWorkflow(f.ctx, types.Workflow{
		WorkflowId: 1,
		Owner:      strings.ToUpper(canonicalOwner),
		Name:       "Legacy Workflow",
		PriceUor:   testUOR(60),
		StepCount:  2,
		Status:     types.RegistryStatusActive,
	}))

	_, err := ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    canonicalOwner,
		WorkflowId: 1,
		Name:       "Updated Legacy Workflow",
		PriceUor:   testUOR(80),
		StepCount:  3,
		Status:     types.RegistryStatusActive,
	})

	require.NoError(t, err)
	workflow, err := f.keeper.GetWorkflow(f.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "Updated Legacy Workflow", workflow.Name)
}

func TestMsgUpdateWorkflowRequiresOwnerAndValidStatus(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)

	resp, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
		Creator:   owner,
		Name:      "Short Video",
		PriceUor:  testUOR(60),
		StepCount: 4,
	})
	require.NoError(t, err)

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    testAddress(t, 2),
		WorkflowId: resp.WorkflowId,
		Name:       "Hacked",
		PriceUor:   testUOR(90),
		StepCount:  6,
		Status:     types.RegistryStatusActive,
	})
	require.ErrorContains(t, err, "owner")

	_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    owner,
		WorkflowId: resp.WorkflowId,
		Name:       "Short Video",
		PriceUor:   testUOR(90),
		StepCount:  6,
		Status:     "archived",
	})
	require.ErrorContains(t, err, "status")
}

func TestMsgUpdateWorkflowRejectsMismatchedStoredWorkflowIDAsInternal(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.Workflows.Set(f.ctx, 1, types.Workflow{
		WorkflowId: 2,
		Owner:      owner,
		Name:       "Corrupted Workflow",
		PriceUor:   testUOR(60),
		StepCount:  4,
		Status:     types.RegistryStatusActive,
	}))

	_, err := ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    owner,
		WorkflowId: 1,
		Name:       "Should Not Move",
		PriceUor:   testUOR(90),
		StepCount:  6,
		Status:     types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "workflow_id")
	// Workflows 表 key 和 value.WorkflowId 不一致会让更新把记录迁移到另一个主键，必须按内部状态错误处理。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored workflow id should use Registry internal error: %v", err)
	require.False(t, types.ErrUnauthorized.Is(err), "mismatched stored workflow id must not be reported as permission failure")
	_, workflowErr := f.keeper.GetWorkflow(f.ctx, 2)
	require.ErrorIs(t, workflowErr, types.ErrWorkflowNotFound)
}

func TestMsgUpdateWorkflowRejectsInvalidStoredOwnerAsInternal(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.Workflows.Set(f.ctx, 1, types.Workflow{
		WorkflowId: 1,
		Owner:      "not-a-valid-owner",
		Name:       "Corrupted Workflow",
		PriceUor:   testUOR(60),
		StepCount:  4,
		Status:     types.RegistryStatusActive,
	}))

	_, err := ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{
		Creator:    testAddress(t, 1),
		WorkflowId: 1,
		Name:       "Should Not Repair Owner",
		PriceUor:   testUOR(90),
		StepCount:  6,
		Status:     types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "workflow owner")
	// workflow.owner 是目录项权限锚点，坏存量 owner 应暴露为链上状态损坏而不是普通无权限。
	require.True(t, types.ErrInternal.Is(err), "invalid stored workflow owner should use Registry internal error: %v", err)
	require.False(t, types.ErrUnauthorized.Is(err), "invalid stored workflow owner must not be reported as permission failure")
	stored, getErr := f.keeper.Workflows.Get(f.ctx, 1)
	require.NoError(t, getErr)
	require.Equal(t, "not-a-valid-owner", stored.Owner)
	require.Equal(t, "Corrupted Workflow", stored.Name)
}
