// Package chainpaths 集中维护 Origins 三个业务模块的 Cosmos REST Gateway 路径。
// 本包只拼接已经由调用方校验过的路径段，不负责网络请求、查询参数、超时或响应解码。
package chainpaths

const (
	// RegistryV1 是 Registry 模块自定义 REST 查询的版本根路径。
	RegistryV1 = "/origins/registry/v1"
	// RegistryParams 查询 Registry 模块当前参数。
	RegistryParams = RegistryV1 + "/params"
	// RegistryAgents 分页查询全部 Agent。
	RegistryAgents = RegistryV1 + "/agents"
	// RegistryWorkflows 分页查询全部 Workflow。
	RegistryWorkflows = RegistryV1 + "/workflows"

	// ResourceV1 是 Resource 模块自定义 REST 查询的版本根路径。
	ResourceV1 = "/origins/resource/v1"
	// ResourceParams 查询 Resource 模块当前参数。
	ResourceParams = ResourceV1 + "/params"
	// ResourceResources 分页查询资源挂牌。
	ResourceResources = ResourceV1 + "/resources"
	// ResourceLeases 分页查询租赁记录。
	ResourceLeases = ResourceV1 + "/leases"

	// RunV1 是 Run 模块自定义 REST 查询的版本根路径。
	RunV1 = "/origins/run/v1"
	// RunParams 查询 Run 模块当前参数。
	RunParams = RunV1 + "/params"
	// RunRecentRuns 分页查询最近创建的 Run。
	RunRecentRuns = RunV1 + "/recent-runs"
	// RunAuthorizations 分页查询全部消费授权。
	RunAuthorizations = RunV1 + "/authorizations"
	// RunUsageCharges 分页查询全部 Run 消费流水。
	RunUsageCharges = RunV1 + "/charges"
)

// RegistryAgent 构造按 Agent ID 查询单条记录的路径。
// agentID 必须由调用方先校验为规范的正十进制整数文本。
func RegistryAgent(agentID string) string {
	return RegistryAgents + "/" + agentID
}

// RegistryAgentsByOwner 构造按所有者查询 Agent 列表的路径。
// owner 必须由调用方先规范化并校验为合法的 Origins Bech32 账户地址。
func RegistryAgentsByOwner(owner string) string {
	return RegistryV1 + "/owners/" + owner + "/agents"
}

// RegistryWorkflow 构造按 Workflow ID 查询单条记录的路径。
// workflowID 必须由调用方先校验为规范的正十进制整数文本。
func RegistryWorkflow(workflowID string) string {
	return RegistryWorkflows + "/" + workflowID
}

// RegistryWorkflowsByOwner 构造按所有者查询 Workflow 列表的路径。
// owner 必须由调用方先规范化并校验为合法的 Origins Bech32 账户地址。
func RegistryWorkflowsByOwner(owner string) string {
	return RegistryV1 + "/owners/" + owner + "/workflows"
}

// Resource 构造按资源 ID 查询单条 ResourceListing 的路径。
// resourceID 必须由调用方先校验为规范的正十进制整数文本。
func Resource(resourceID string) string {
	return ResourceResources + "/" + resourceID
}

// Lease 构造按租赁 ID 查询单条 LeaseRecord 的路径。
// leaseID 必须由调用方先校验为规范的正十进制整数文本。
func Lease(leaseID string) string {
	return ResourceLeases + "/" + leaseID
}

// Run 构造按 Run ID 查询单条执行记录的路径。
// runID 必须由调用方先校验为规范的正十进制整数文本。
func Run(runID string) string {
	return RunV1 + "/runs/" + runID
}

// RunsByCreator 构造按创建者地址查询 Run 列表的路径。
// creator 必须由调用方先规范化并校验为合法的 Origins Bech32 账户地址。
func RunsByCreator(creator string) string {
	return RunV1 + "/creators/" + creator + "/runs"
}

// RunsByTarget 构造按业务目标查询 Run 列表的路径。
// runType 必须由调用方限制为 agent 或 workflow，targetID 必须是规范的正十进制整数文本。
func RunsByTarget(runType, targetID string) string {
	return RunV1 + "/targets/" + runType + "/" + targetID + "/runs"
}

// RunsByOperator 构造按最近操作人地址查询 Run 列表的路径。
// operator 必须由调用方先规范化并校验为合法的 Origins Bech32 账户地址。
func RunsByOperator(operator string) string {
	return RunV1 + "/operators/" + operator + "/runs"
}

// RunAuthorizationByOwner 构造查询某个所有者当前全局消费授权的路径。
// owner 必须由调用方先规范化并校验为合法的 Origins Bech32 账户地址。
func RunAuthorizationByOwner(owner string) string {
	return RunV1 + "/owners/" + owner + "/authorization"
}

// RunAuthorization 构造按不可复用授权 ID 查询历史授权的路径。
// authorizationID 必须由调用方先校验为规范的正十进制整数文本。
func RunAuthorization(authorizationID string) string {
	return RunAuthorizations + "/" + authorizationID
}

// RunAuthorizationCharges 构造查询某次授权全部消费流水的路径。
// authorizationID 必须由调用方先校验为规范的正十进制整数文本。
func RunAuthorizationCharges(authorizationID string) string {
	return RunAuthorization(authorizationID) + "/charges"
}

// RunCharges 构造查询某个 Run 全部消费流水的路径。
// runID 必须由调用方先校验为规范的正十进制整数文本。
func RunCharges(runID string) string {
	return Run(runID) + "/charges"
}

// RunCharge 构造按 Run ID 与使用序号查询唯一消费流水的路径。
// 两个参数都必须由调用方先校验为规范的正十进制整数文本。
func RunCharge(runID, usageSequence string) string {
	return RunCharges(runID) + "/" + usageSequence
}
