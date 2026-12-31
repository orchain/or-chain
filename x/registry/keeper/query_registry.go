package keeper

import (
	"context"

	"orchain/x/registry/types"
)

func (q queryServer) Agent(ctx context.Context, req *types.QueryAgentRequest) (*types.QueryAgentResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// Agent 自增主键从 1 开始，0 只能来自错误的客户端入参；提前拦截可让调用方明确区分“请求非法”和“记录不存在”。
	if req.AgentId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("agent_id must be positive")
	}

	agent, err := q.k.GetAgent(ctx, req.AgentId)
	if err != nil {
		return nil, err
	}
	params, err := q.k.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateStoredAgentForRead(q.k.addressCodec, params, agent); err != nil {
		return nil, err
	}
	return &types.QueryAgentResponse{Agent: agent}, nil
}

func (q queryServer) Agents(ctx context.Context, req *types.QueryAgentsRequest) (*types.QueryAgentsResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}

	agents, pageRes, err := q.k.paginateAgents(ctx, req.Pagination, "")
	if err != nil {
		return nil, err
	}
	return &types.QueryAgentsResponse{Agents: agents, Pagination: pageRes}, nil
}

func (q queryServer) AgentsByOwner(ctx context.Context, req *types.QueryAgentsByOwnerRequest) (*types.QueryAgentsByOwnerResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// QueryServer 不做写入权限判断，只校验请求地址格式，再交给 Keeper 组合分页查询。
	if err := validateAddress(q.k.addressCodec, "owner", req.Owner); err != nil {
		return nil, err
	}

	agents, pageRes, err := q.k.paginateAgents(ctx, req.Pagination, req.Owner)
	if err != nil {
		return nil, err
	}
	return &types.QueryAgentsByOwnerResponse{Agents: agents, Pagination: pageRes}, nil
}

func (q queryServer) Workflow(ctx context.Context, req *types.QueryWorkflowRequest) (*types.QueryWorkflowResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// Workflow 自增主键同样从 1 开始，0 不应继续访问状态库，否则会被误报成 workflow not found。
	if req.WorkflowId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("workflow_id must be positive")
	}

	workflow, err := q.k.GetWorkflow(ctx, req.WorkflowId)
	if err != nil {
		return nil, err
	}
	params, err := q.k.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateStoredWorkflowForRead(q.k.addressCodec, params, workflow); err != nil {
		return nil, err
	}
	return &types.QueryWorkflowResponse{Workflow: workflow}, nil
}

func (q queryServer) Workflows(ctx context.Context, req *types.QueryWorkflowsRequest) (*types.QueryWorkflowsResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}

	workflows, pageRes, err := q.k.paginateWorkflows(ctx, req.Pagination, "")
	if err != nil {
		return nil, err
	}
	return &types.QueryWorkflowsResponse{Workflows: workflows, Pagination: pageRes}, nil
}

func (q queryServer) WorkflowsByOwner(ctx context.Context, req *types.QueryWorkflowsByOwnerRequest) (*types.QueryWorkflowsByOwnerResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// owner 查询必须传合法地址，避免空 owner 被误当作“查全部”的业务接口使用。
	if err := validateAddress(q.k.addressCodec, "owner", req.Owner); err != nil {
		return nil, err
	}

	workflows, pageRes, err := q.k.paginateWorkflows(ctx, req.Pagination, req.Owner)
	if err != nil {
		return nil, err
	}
	return &types.QueryWorkflowsByOwnerResponse{Workflows: workflows, Pagination: pageRes}, nil
}
