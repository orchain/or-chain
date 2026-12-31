package types

const (
	// EventTypeLeaseActivated 表示 operator 已确认服务器真实开通。
	EventTypeLeaseActivated = "lease_activated"
	// EventTypeLeaseCancelled 表示 created Lease 被用户取消或因开通问题终止。
	EventTypeLeaseCancelled = "lease_cancelled"
	// EventTypeLeaseTerminated 表示 active Lease 因资源方故障或平台紧急原因提前终止。
	EventTypeLeaseTerminated = "lease_terminated"
	// EventTypeLeaseExpired 表示 active Lease 已按固定套餐期限自然到期。
	EventTypeLeaseExpired = "lease_expired"
	// EventTypeLeasePaidOut 表示激活交易已把全部租金一次性转入 Lease 固化的 payee。
	EventTypeLeasePaidOut = "lease_paid_out"
	// EventTypeLeaseRefunded 表示 created Lease 在激活前把完整托管金额退回 lessee。
	EventTypeLeaseRefunded = "lease_refunded"

	// AttributeKeyLeaseID 是租约事件的租约主键。
	AttributeKeyLeaseID = "lease_id"
	// AttributeKeyResourceID 是租约关联的资源主键。
	AttributeKeyResourceID = "resource_id"
	// AttributeKeyLessee 是租约付款人和使用者。
	AttributeKeyLessee = "lessee"
	// AttributeKeyPayee 是创建时固化的收入接收者。
	AttributeKeyPayee = "payee"
	// AttributeKeyOperator 是执行状态回写的平台资源执行器。
	AttributeKeyOperator = "operator"
	// AttributeKeyReason 是取消或异常终止的固定原因。
	AttributeKeyReason = "reason"
	// AttributeKeyStartAt 是真实激活共识时间。
	AttributeKeyStartAt = "start_at"
	// AttributeKeyEndAt 是固定套餐的真实结束时间。
	AttributeKeyEndAt = "end_at"
	// AttributeKeyPaidOutUOR 是激活时一次性向 payee 支付的总金额。
	AttributeKeyPaidOutUOR = "paid_out_uor"
	// AttributeKeyRefundedUOR 是累计已向 lessee 退款的金额。
	AttributeKeyRefundedUOR = "refunded_uor"
)
