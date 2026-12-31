package keeper

import (
	"context"

	"orchain/x/registry/types"
)

// ValidateGenesis 校验 Registry 创世快照中所有业务字段、账户地址、主键和自增游标，不写入任何状态。
// AppModule.ValidateGenesis 与 InitGenesis 必须共用本入口，保证 `originsd genesis validate` 不会放过启动时才失败的坏 owner。
func (k Keeper) ValidateGenesis(genState types.GenesisState) error {
	var maxAgentID uint64
	for _, agent := range genState.Agents {
		if agent.AgentId > maxAgentID {
			maxAgentID = agent.AgentId
		}
	}
	if err := validateNextID("next_agent_id", genState.NextAgentId, maxAgentID); err != nil {
		// Keeper 层保留 ErrOverflow 等稳定错误分类，不能先经过 protobuf 纯校验后统一包成 invalid request。
		return err
	}
	var maxWorkflowID uint64
	for _, workflow := range genState.Workflows {
		if workflow.WorkflowId > maxWorkflowID {
			maxWorkflowID = workflow.WorkflowId
		}
	}
	if err := validateNextID("next_workflow_id", genState.NextWorkflowId, maxWorkflowID); err != nil {
		return err
	}
	// 允许重置链后，两个 next_id 都是 Genesis 强制字段；
	// 不再先做 max+1 兼容推导，确保 CLI 预检能在节点启动前发现缺失的发号状态。
	if err := genState.Validate(); err != nil {
		return types.ErrInvalidRequest.Wrap(err.Error())
	}

	seenAgents := make(map[uint64]struct{}, len(genState.Agents))
	for _, agent := range genState.Agents {
		if err := validateUniqueRegistryID("agent", seenAgents, agent.AgentId); err != nil {
			return err
		}
		if err := validateAddress(k.addressCodec, "agent owner", agent.Owner); err != nil {
			return err
		}
		if err := validateTextLength("agent name", agent.Name, genState.Params.MaxAgentNameLength, true); err != nil {
			return err
		}
		if err := validateTextLength("agent summary", agent.Summary, genState.Params.MaxAgentSummaryLength, false); err != nil {
			return err
		}
		if err := validateTextLength("agent_type", agent.AgentType, genState.Params.MaxAgentTypeLength, true); err != nil {
			return err
		}
		if err := validateTextLength("agent cover_uri", agent.CoverUri, genState.Params.MaxCoverUriLength, false); err != nil {
			return err
		}
		if err := validateTextLength("agent metadata_uri", agent.MetadataUri, genState.Params.MaxMetadataUriLength, false); err != nil {
			return err
		}
		if err := validateGenesisStatus("agent", agent.AgentId, agent.Status); err != nil {
			return err
		}
	}
	seenWorkflows := make(map[uint64]struct{}, len(genState.Workflows))
	for _, workflow := range genState.Workflows {
		if err := validateUniqueRegistryID("workflow", seenWorkflows, workflow.WorkflowId); err != nil {
			return err
		}
		if err := validateAddress(k.addressCodec, "workflow owner", workflow.Owner); err != nil {
			return err
		}
		if err := validateTextLength("workflow name", workflow.Name, genState.Params.MaxWorkflowNameLength, true); err != nil {
			return err
		}
		if err := validateTextLength("workflow summary", workflow.Summary, genState.Params.MaxWorkflowSummaryLength, false); err != nil {
			return err
		}
		if err := validateTextLength("workflow metadata_uri", workflow.MetadataUri, genState.Params.MaxMetadataUriLength, false); err != nil {
			return err
		}
		if err := validateGenesisStatus("workflow", workflow.WorkflowId, workflow.Status); err != nil {
			return err
		}
	}
	return nil
}

// InitGenesis 根据传入的 genesis state 初始化模块状态。
func (k Keeper) InitGenesis(ctx context.Context, genState types.GenesisState) error {
	// 所有可能失败的纯校验必须先完成，再开始写 Params/主记录；
	// 避免 Workflow owner 等后置错误导致前面的 Agent 已经被半截导入。
	if err := k.ValidateGenesis(genState); err != nil {
		return err
	}
	if err := k.Params.Set(ctx, genState.Params); err != nil {
		return err
	}
	for _, agent := range genState.Agents {
		canonicalOwner, err := canonicalAddress(k.addressCodec, "agent owner", agent.Owner)
		if err != nil {
			return err
		}
		// Genesis 可接受合法的大写 Bech32 输入，但状态库只保存 codec 生成的 canonical owner，避免权限与 owner 查询大小写分裂。
		agent.Owner = canonicalOwner
		// 旧 Genesis 中 fixed 模式未设置的 Coin 会被规范为 0uor，保证落库后所有金额字段都有统一 denom。
		agent.BaseUor = canonicalOptionalUOR(agent.BaseUor)
		agent.InputTokenRateUor = canonicalOptionalUOR(agent.InputTokenRateUor)
		agent.OutputTokenRateUor = canonicalOptionalUOR(agent.OutputTokenRateUor)
		if err := k.SetAgent(ctx, agent); err != nil {
			return err
		}
	}
	if err := k.NextAgentID.Set(ctx, genState.NextAgentId); err != nil {
		return err
	}
	for _, workflow := range genState.Workflows {
		canonicalOwner, err := canonicalAddress(k.addressCodec, "workflow owner", workflow.Owner)
		if err != nil {
			return err
		}
		// Workflow owner 和 Agent owner 采用相同 canonical 化，保证后续 EVM caller 能按同一底层账户更新。
		workflow.Owner = canonicalOwner
		if err := k.SetWorkflow(ctx, workflow); err != nil {
			return err
		}
	}
	return k.NextWorkflowID.Set(ctx, genState.NextWorkflowId)
}

// ExportGenesis 导出模块当前 genesis 状态。
func (k Keeper) ExportGenesis(ctx context.Context) (*types.GenesisState, error) {
	var err error

	genesis := &types.GenesisState{}
	genesis.Params, err = k.Params.Get(ctx)
	if err != nil {
		return nil, err
	}
	if err := genesis.Params.Validate(); err != nil {
		// 导出使用 Params 校验存量记录长度；非法参数必须先失败，不能把零上限误报成某条业务记录损坏。
		return nil, types.ErrInternal.Wrapf("invalid stored params: %v", err)
	}

	err = k.Agents.Walk(ctx, nil, func(id uint64, agent types.Agent) (bool, error) {
		if agent.AgentId != id {
			// Registry 导出不能携带主键漂移的 Agent，否则重启后更新/查询会按不同 ID 解释同一记录。
			return true, types.ErrInternal.Wrapf("agent_id mismatch: key %d value %d", id, agent.AgentId)
		}
		if err := validateStoredAgentForRead(k.addressCodec, genesis.Params, agent); err != nil {
			// 导出的 Agent 会成为下一次 InitGenesis 的输入，必须在导出时拒绝空 agent_type、坏计费和坏状态。
			return true, err
		}
		canonicalOwner, err := canonicalStoredAddress(k.addressCodec, "agent owner", agent.Owner)
		if err != nil {
			return true, err
		}
		// 导出是旧状态迁移边界；把合法大小写别名收敛为 canonical owner 后，重启不会继续传播多种文本身份。
		agent.Owner = canonicalOwner
		genesis.Agents = append(genesis.Agents, agent)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	err = k.Workflows.Walk(ctx, nil, func(id uint64, workflow types.Workflow) (bool, error) {
		if workflow.WorkflowId != id {
			// Workflow 主键漂移会让导出的目录无法和原链状态一一对应，必须阻止导出。
			return true, types.ErrInternal.Wrapf("workflow_id mismatch: key %d value %d", id, workflow.WorkflowId)
		}
		if err := validateStoredWorkflowForRead(k.addressCodec, genesis.Params, workflow); err != nil {
			// Workflow 导出同样复用查询读路径校验，避免坏 price_uor、step_count 或状态进入迁移文件。
			return true, err
		}
		canonicalOwner, err := canonicalStoredAddress(k.addressCodec, "workflow owner", workflow.Owner)
		if err != nil {
			return true, err
		}
		workflow.Owner = canonicalOwner
		genesis.Workflows = append(genesis.Workflows, workflow)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	// 发号序列是可重启状态的一部分；缺失或坏值都必须直接阻止导出，
	// 不能在导出阶段再扫描主表生成一个看似健康但来源不可信的新游标。
	genesis.NextAgentId, err = k.NextAgentID.Get(ctx)
	if err != nil {
		return nil, err
	}

	// Workflow 序列采用相同的 fail-closed 规则，防止导出文件掩盖状态损坏。
	genesis.NextWorkflowId, err = k.NextWorkflowID.Get(ctx)
	if err != nil {
		return nil, err
	}

	if err := genesis.Validate(); err != nil {
		// Registry 导出结果必须能被 InitGenesis 直接重放；
		// 所以导出阶段也要校验 Agent/Workflow 字段、计费快照和 next_id 关系，防止迁移文件携带坏目录项。
		return nil, types.ErrInternal.Wrap(err.Error())
	}

	return genesis, nil
}
