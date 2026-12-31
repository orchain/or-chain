package keeper

import (
	"context"
	"strconv"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/x/registry/types"
)

const (
	eventTypeAgentRegistered    = "agent_registered"
	eventTypeAgentUpdated       = "agent_updated"
	eventTypeWorkflowRegistered = "workflow_registered"
	eventTypeWorkflowUpdated    = "workflow_updated"

	attributeKeyCreator    = "creator"
	attributeKeyOwner      = "owner"
	attributeKeyAgentID    = "agent_id"
	attributeKeyWorkflowID = "workflow_id"
	attributeKeyStatus     = "status"
)

// RegisterAgent 是创建 Agent 的原生写入口。
// CLI/gRPC 交易和 Registry precompile 最终都会走到这里，所以字段校验、owner 归属和事件都集中在这一层。
func (m msgServer) RegisterAgent(ctx context.Context, msg *types.MsgRegisterAgent) (*types.MsgRegisterAgentResponse, error) {
	if msg == nil {
		// nil 注册请求不需要读取链状态即可判定为请求错误，避免 Params 缺失时误报内部错误。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// 请求对象属于上层调用方，不能原地改写；复制后把合法的大写 Bech32 收敛为唯一 canonical owner。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateAgentCreateMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}

	id, err := m.nextAgentID(ctx)
	if err != nil {
		return nil, err
	}

	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	// creator 只用于签名校验，真正写入状态的 owner 固定等于 creator，避免前端替别人注册资产。
	agent := types.Agent{
		AgentId:            id,
		Owner:              msg.Creator,
		Name:               strings.TrimSpace(msg.Name),
		Summary:            strings.TrimSpace(msg.Summary),
		AgentType:          strings.TrimSpace(msg.AgentType),
		CoverUri:           strings.TrimSpace(msg.CoverUri),
		PriceUor:           msg.PriceUor,
		Status:             types.RegistryStatusActive,
		MetadataUri:        strings.TrimSpace(msg.MetadataUri),
		BillingMode:        types.NormalizeAgentBillingMode(strings.TrimSpace(msg.BillingMode)),
		BaseUor:            canonicalOptionalUOR(msg.BaseUor),
		InputTokenRateUor:  canonicalOptionalUOR(msg.InputTokenRateUor),
		OutputTokenRateUor: canonicalOptionalUOR(msg.OutputTokenRateUor),
		TokenRateUnit:      msg.TokenRateUnit,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := m.SetAgent(ctx, agent); err != nil {
		return nil, err
	}

	// 原生事件提供给索引器和 CLI/gRPC 验收；EVM precompile 后续会输出对应 receipt log。
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeAgentRegistered,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyOwner, agent.Owner),
			sdk.NewAttribute(attributeKeyAgentID, strconv.FormatUint(agent.AgentId, 10)),
			sdk.NewAttribute(attributeKeyStatus, agent.Status),
		),
	)

	return &types.MsgRegisterAgentResponse{AgentId: id}, nil
}

func (m msgServer) UpdateAgent(ctx context.Context, msg *types.MsgUpdateAgent) (*types.MsgUpdateAgentResponse, error) {
	if msg == nil {
		// 更新入口先拒绝 nil 消息，保证请求格式错误不会被后续 Params 读取错误覆盖。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// EVM caller 总是 canonical 小写，但原生 Msg 也可携带合法大写地址；统一后再做执行器与 owner 权限判断。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateAgentUpdateMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}

	agent, err := m.GetAgent(ctx, msg.AgentId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredAgentForRead(m.addressCodec, params, agent); err != nil {
		// 更新会保留 agent_type、owner 等身份字段；写回前必须确认存量 Agent 本身仍满足目录不变量。
		return nil, err
	}
	isOwner, err := storedAddressEquals(m.addressCodec, "agent owner", agent.Owner, msg.Creator)
	if err != nil {
		return nil, err
	}
	if !isOwner {
		return nil, types.ErrUnauthorized.Wrapf("creator %s is not agent owner", msg.Creator)
	}
	// 成功更新旧状态时顺手把合法的大写 owner 规范化，后续查询、事件和 Run.payee 快照都只看到一种文本身份。
	agent.Owner, err = canonicalStoredAddress(m.addressCodec, "agent owner", agent.Owner)
	if err != nil {
		return nil, err
	}

	// 更新只改可变展示字段和状态，不允许修改 owner、agent_type、created_at 等身份字段。
	agent.Name = strings.TrimSpace(msg.Name)
	agent.Summary = strings.TrimSpace(msg.Summary)
	agent.CoverUri = strings.TrimSpace(msg.CoverUri)
	agent.PriceUor = msg.PriceUor
	agent.Status = msg.Status
	agent.MetadataUri = strings.TrimSpace(msg.MetadataUri)
	agent.BillingMode = types.NormalizeAgentBillingMode(strings.TrimSpace(msg.BillingMode))
	agent.BaseUor = canonicalOptionalUOR(msg.BaseUor)
	agent.InputTokenRateUor = canonicalOptionalUOR(msg.InputTokenRateUor)
	agent.OutputTokenRateUor = canonicalOptionalUOR(msg.OutputTokenRateUor)
	agent.TokenRateUnit = msg.TokenRateUnit
	agent.UpdatedAt = sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	if err := m.SetAgent(ctx, agent); err != nil {
		return nil, err
	}

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeAgentUpdated,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyOwner, agent.Owner),
			sdk.NewAttribute(attributeKeyAgentID, strconv.FormatUint(agent.AgentId, 10)),
			sdk.NewAttribute(attributeKeyStatus, agent.Status),
		),
	)

	return &types.MsgUpdateAgentResponse{}, nil
}

func (m msgServer) RegisterWorkflow(ctx context.Context, msg *types.MsgRegisterWorkflow) (*types.MsgRegisterWorkflowResponse, error) {
	if msg == nil {
		// nil Workflow 注册消息是调用方错误，应在访问 Params 或分配 ID 前立即拒绝。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// Workflow 注册与 Agent 注册共享 owner 规范化规则，避免同一账户在两个目录表中产生不同大小写表示。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateWorkflowCreateMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}

	id, err := m.nextWorkflowID(ctx)
	if err != nil {
		return nil, err
	}

	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	// Workflow 是一组链下步骤的链上目录项，step_count 只描述流程复杂度，不在链上执行步骤。
	workflow := types.Workflow{
		WorkflowId:  id,
		Owner:       msg.Creator,
		Name:        strings.TrimSpace(msg.Name),
		Summary:     strings.TrimSpace(msg.Summary),
		PriceUor:    msg.PriceUor,
		StepCount:   msg.StepCount,
		Status:      types.RegistryStatusActive,
		MetadataUri: strings.TrimSpace(msg.MetadataUri),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := m.SetWorkflow(ctx, workflow); err != nil {
		return nil, err
	}

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeWorkflowRegistered,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyOwner, workflow.Owner),
			sdk.NewAttribute(attributeKeyWorkflowID, strconv.FormatUint(workflow.WorkflowId, 10)),
			sdk.NewAttribute(attributeKeyStatus, workflow.Status),
		),
	)

	return &types.MsgRegisterWorkflowResponse{WorkflowId: id}, nil
}

func (m msgServer) UpdateWorkflow(ctx context.Context, msg *types.MsgUpdateWorkflow) (*types.MsgUpdateWorkflowResponse, error) {
	if msg == nil {
		// nil Workflow 更新消息不能继续读取链状态，先返回 invalid request 让调用方明确修正请求。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// 复制并规范化 creator，既保持请求对象不可变，也让 native Msg 与 EVM msg.sender 使用同一 owner 身份口径。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateWorkflowUpdateMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}

	workflow, err := m.GetWorkflow(ctx, msg.WorkflowId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredWorkflowForRead(m.addressCodec, params, workflow); err != nil {
		// 更新会保留 owner、created_at 等存量字段；写回前先拒绝不满足当前 Params 的历史坏状态。
		return nil, err
	}
	isOwner, err := storedAddressEquals(m.addressCodec, "workflow owner", workflow.Owner, msg.Creator)
	if err != nil {
		return nil, err
	}
	if !isOwner {
		return nil, types.ErrUnauthorized.Wrapf("creator %s is not workflow owner", msg.Creator)
	}
	// 更新旧 Workflow 时把 owner 迁移到 canonical 表示，不改变底层账户和业务所有权。
	workflow.Owner, err = canonicalStoredAddress(m.addressCodec, "workflow owner", workflow.Owner)
	if err != nil {
		return nil, err
	}

	// 和 Agent 一样，更新路径保留 owner 和 created_at，减少历史记录解释成本。
	workflow.Name = strings.TrimSpace(msg.Name)
	workflow.Summary = strings.TrimSpace(msg.Summary)
	workflow.PriceUor = msg.PriceUor
	workflow.StepCount = msg.StepCount
	workflow.Status = msg.Status
	workflow.MetadataUri = strings.TrimSpace(msg.MetadataUri)
	workflow.UpdatedAt = sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	if err := m.SetWorkflow(ctx, workflow); err != nil {
		return nil, err
	}

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeWorkflowUpdated,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyOwner, workflow.Owner),
			sdk.NewAttribute(attributeKeyWorkflowID, strconv.FormatUint(workflow.WorkflowId, 10)),
			sdk.NewAttribute(attributeKeyStatus, workflow.Status),
		),
	)

	return &types.MsgUpdateWorkflowResponse{}, nil
}

func (k Keeper) loadParams(ctx context.Context) (types.Params, error) {
	params, err := k.Params.Get(ctx)
	if err != nil {
		// Registry Params 缺失或解码失败代表链状态异常，注册/更新入口不能继续写 Agent 或 Workflow。
		return types.Params{}, types.ErrInternal.Wrapf("failed to load params: %v", err)
	}
	if err := params.Validate(); err != nil {
		// 非法存量 Params 可能来自旧版本或错误迁移，业务 Msg 应按内部状态错误拒绝而不是归咎用户字段。
		return types.Params{}, types.ErrInternal.Wrap(err.Error())
	}
	return params, nil
}
