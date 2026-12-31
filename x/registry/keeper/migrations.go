package keeper

import (
	"context"

	"orchain/x/registry/types"
)

// Migrate2To3 为 v2 Params 补齐 agent_type、cover_uri 与 metadata_uri 三个长度限制。
// protobuf 解码旧状态时新增字段会自然得到零值；迁移必须在写入新 Params 前验证全部目录记录，
// 否则升级成功后可能留下无法查询、无法更新、也无法导出的“僵尸” Agent 或 Workflow。
func (k Keeper) Migrate2To3(ctx context.Context) error {
	params, err := k.Params.Get(ctx)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to load v2 registry params: %v", err)
	}

	defaults := types.DefaultParams()
	if params.MaxAgentTypeLength == 0 {
		params.MaxAgentTypeLength = defaults.MaxAgentTypeLength
	}
	if params.MaxCoverUriLength == 0 {
		params.MaxCoverUriLength = defaults.MaxCoverUriLength
	}
	if params.MaxMetadataUriLength == 0 {
		params.MaxMetadataUriLength = defaults.MaxMetadataUriLength
	}
	if err := params.Validate(); err != nil {
		// 非零的新字段可能来自人工预迁移或异常状态；仍需遵守治理安全上限，不能借升级绕过 Params.Validate。
		return types.ErrInternal.Wrapf("invalid migrated registry params: %v", err)
	}

	if err := k.Agents.Walk(ctx, nil, func(id uint64, agent types.Agent) (bool, error) {
		if agent.AgentId != id {
			return true, types.ErrInternal.Wrapf("agent_id mismatch during v2 to v3 migration: key %d value %d", id, agent.AgentId)
		}
		if err := validateStoredAgentForRead(k.addressCodec, params, agent); err != nil {
			return true, err
		}
		return false, nil
	}); err != nil {
		return err
	}

	if err := k.Workflows.Walk(ctx, nil, func(id uint64, workflow types.Workflow) (bool, error) {
		if workflow.WorkflowId != id {
			return true, types.ErrInternal.Wrapf("workflow_id mismatch during v2 to v3 migration: key %d value %d", id, workflow.WorkflowId)
		}
		if err := validateStoredWorkflowForRead(k.addressCodec, params, workflow); err != nil {
			return true, err
		}
		return false, nil
	}); err != nil {
		return err
	}

	// 所有潜在失败检查完成后才写 Params，使测试上下文和真正的升级事务都保持“全成或全败”语义。
	if err := k.Params.Set(ctx, params); err != nil {
		return types.ErrInternal.Wrapf("failed to store v3 registry params: %v", err)
	}
	return nil
}
