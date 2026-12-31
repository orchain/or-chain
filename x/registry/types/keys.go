package types

import "cosmossdk.io/collections"

const (
	// ModuleName 定义模块名称。
	ModuleName = "registry"

	// StoreKey 定义模块主 store key。
	StoreKey = ModuleName

	// GovModuleName 复制 gov 模块名，用于避免直接依赖 x/gov。
	// 如果上游 gov 模块名发生变化，这里也应同步更新。
	// 参考：https://github.com/cosmos/cosmos-sdk/blob/v0.52.0-beta.2/x/gov/types/keys.go#L9
	GovModuleName = "gov"
)

// ParamsKey 是读取 Params 的状态前缀。
var ParamsKey = collections.NewPrefix("p_registry")

// AgentsKey 是 Agent 主表前缀，key 为 agent_id。
var AgentsKey = collections.NewPrefix("agents")

// WorkflowsKey 是 Workflow 主表前缀，key 为 workflow_id。
var WorkflowsKey = collections.NewPrefix("workflows")

// NextAgentIDKey 保存下一个可分配的 Agent 自增 ID。
var NextAgentIDKey = collections.NewPrefix("next_agent_id")

// NextWorkflowIDKey 保存下一个可分配的 Workflow 自增 ID。
var NextWorkflowIDKey = collections.NewPrefix("next_workflow_id")
