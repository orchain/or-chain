package types

const (
	// EventTypeRunCreated 是 Run 创建并绑定全局授权后发出的链上索引事件。
	EventTypeRunCreated = "run_created"
	// EventTypeRunStatusUpdated 是 Run 离散状态被授权执行器推进后发出的链上索引事件。
	EventTypeRunStatusUpdated = "run_status_updated"
	// EventTypeRunAuthorizationCreated 是用户创建全局 Run 消费授权后的事件。
	EventTypeRunAuthorizationCreated = "run_authorization_created"
	// EventTypeRunAuthorizationUpdated 是用户修改当前授权额度或有效期后的事件。
	EventTypeRunAuthorizationUpdated = "run_authorization_updated"
	// EventTypePlatformRunCreationUpdated 是用户单独切换平台代建权限后的事件。
	EventTypePlatformRunCreationUpdated = "platform_run_creation_updated"
	// EventTypeRunAuthorizationRevoked 是用户永久撤销当前授权后的事件。
	EventTypeRunAuthorizationRevoked = "run_authorization_revoked"
	// EventTypeRunUsageCharged 是链上确定性计算并直接完成一笔 OR 扣费后的事件。
	EventTypeRunUsageCharged = "run_usage_charged"

	// AttributeKeyCreator 标记创建 Run 的用户地址。
	AttributeKeyCreator = "creator"
	// AttributeKeyOperator 标记推进状态或原子完成 Run 的平台授权执行器地址。
	AttributeKeyOperator = "operator"
	// AttributeKeyRunID 标记 Run 主记录的自增主键。
	AttributeKeyRunID = "run_id"
	// AttributeKeyRunType 标记本次 Run 指向 Agent 还是 Workflow。
	AttributeKeyRunType = "run_type"
	// AttributeKeyTargetID 标记本次 Run 对应的 AgentId 或 WorkflowId。
	AttributeKeyTargetID = "target_id"
	// AttributeKeyStatus 标记 Run 事件发生后的最新状态。
	AttributeKeyStatus = "status"
	// AttributeKeyPayee 标记创建时锁定的收款地址。
	AttributeKeyPayee = "payee"
	// AttributeKeyAuthorizationID 标记 Run 绑定或授权管理操作涉及的授权编号。
	AttributeKeyAuthorizationID = "authorization_id"
	// AttributeKeyPlatformRunCreationAllowed 记录用户切换后的平台代建权限值。
	AttributeKeyPlatformRunCreationAllowed = "allow_platform_run_creation"
	// AttributeKeySpendLimitUOR 标记授权生命周期的累计消费上限。
	AttributeKeySpendLimitUOR = "spend_limit_uor"
	// AttributeKeySpentUOR 标记授权在事件发生后的累计已消费金额。
	AttributeKeySpentUOR = "spent_uor"
	// AttributeKeyExpiresAt 标记授权失效的 Unix 秒时间。
	AttributeKeyExpiresAt = "expires_at"
	// AttributeKeyUsageSequence 标记 Run 内严格递增的消费序号。
	AttributeKeyUsageSequence = "usage_sequence"
	// AttributeKeyChargedUOR 标记本次直接支付的 uor。
	AttributeKeyChargedUOR = "charged_uor"
	// AttributeKeyRunChargedUOR 标记本次交易后的 Run 累计消费。
	AttributeKeyRunChargedUOR = "run_charged_uor"
)
