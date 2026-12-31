package types

const (
	// ResourceStatusAvailable 表示资源可租赁。
	ResourceStatusAvailable = "available"
	// ResourceStatusLeased 表示资源已有租赁占用。
	ResourceStatusLeased = "leased"
	// ResourceStatusDisabled 表示资源已停用。
	ResourceStatusDisabled = "disabled"

	// LeaseStatusCreated 表示链上租赁关系已创建，等待链下开通。
	LeaseStatusCreated = "created"
	// LeaseStatusActive 表示链下资源已开通。
	LeaseStatusActive = "active"
	// LeaseStatusExpired 表示租赁自然到期。
	LeaseStatusExpired = "expired"
	// LeaseStatusCancelled 表示租赁被取消或异常回收。
	LeaseStatusCancelled = "cancelled"

	// BillingPeriodMonth 表示固定 30 天包月套餐。
	BillingPeriodMonth = "month"
	// BillingPeriodYear 表示固定 365 天包年套餐。
	BillingPeriodYear = "year"

	// MonthTermSeconds 是包月套餐固定共识秒数。
	// 不使用自然月，避免月底、闰年、时区和夏令时让不同节点得到不同租期。
	MonthTermSeconds int64 = 30 * 24 * 60 * 60
	// YearTermSeconds 是包年套餐固定共识秒数。
	YearTermSeconds int64 = 365 * 24 * 60 * 60

	// TerminationReasonActivationFailed 表示 operator 明确回写开通失败。
	TerminationReasonActivationFailed = "activation_failed"
	// TerminationReasonActivationTimeout 表示 created Lease 超过治理激活截止时间。
	TerminationReasonActivationTimeout = "activation_timeout"
	// TerminationReasonLesseeCancelled 表示 lessee 在激活前主动取消。
	TerminationReasonLesseeCancelled = "lessee_cancelled"
	// TerminationReasonProviderFault 表示资源方在 active 阶段无法继续履约。
	TerminationReasonProviderFault = "provider_fault"
	// TerminationReasonPlatformEmergency 表示平台紧急终止 active Lease。
	TerminationReasonPlatformEmergency = "platform_emergency"
)

// IsValidResourceStatus 校验资源状态。
func IsValidResourceStatus(status string) bool {
	switch status {
	case ResourceStatusAvailable, ResourceStatusLeased, ResourceStatusDisabled:
		return true
	default:
		return false
	}
}

// IsValidLeaseStatus 校验租赁状态。
func IsValidLeaseStatus(status string) bool {
	switch status {
	case LeaseStatusCreated, LeaseStatusActive, LeaseStatusExpired, LeaseStatusCancelled:
		return true
	default:
		return false
	}
}
