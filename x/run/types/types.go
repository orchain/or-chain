package types

const (
	// RunTypeAgent 表示单 Agent 运行。
	RunTypeAgent = "agent"
	// RunTypeWorkflow 表示 Workflow 运行。
	RunTypeWorkflow = "workflow"

	// RunStatusPending 表示运行已创建、等待链下执行。
	RunStatusPending = "pending"
	// RunStatusRunning 表示链下执行中。
	RunStatusRunning = "running"
	// RunStatusCompleted 表示运行完成。
	RunStatusCompleted = "completed"
	// RunStatusFailed 表示运行失败；Fixed 不扣费，Token 保留此前已经确认的逐轮费用。
	RunStatusFailed = "failed"

	// AuthorizationStatusActive 表示授权当前可供创建 Run 和直接扣费。
	AuthorizationStatusActive = "active"
	// AuthorizationStatusExhausted 表示累计消费已经达到授权上限。
	AuthorizationStatusExhausted = "exhausted"
	// AuthorizationStatusExpired 表示当前区块时间已经到达授权有效期。
	AuthorizationStatusExpired = "expired"
	// AuthorizationStatusRevoked 表示 owner 已永久撤销该授权。
	AuthorizationStatusRevoked = "revoked"
)

// IsValidRunType 校验 Run 类型。
func IsValidRunType(runType string) bool {
	return runType == RunTypeAgent || runType == RunTypeWorkflow
}

// IsValidAuthorizationStatus 校验查询层公开的授权动态状态值。
func IsValidAuthorizationStatus(status string) bool {
	switch status {
	case AuthorizationStatusActive, AuthorizationStatusExhausted, AuthorizationStatusExpired, AuthorizationStatusRevoked:
		return true
	default:
		return false
	}
}

// IsValidRunStatus 校验 Run 状态值。
func IsValidRunStatus(status string) bool {
	switch status {
	case RunStatusPending, RunStatusRunning, RunStatusCompleted, RunStatusFailed:
		return true
	default:
		return false
	}
}
