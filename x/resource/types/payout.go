package types

import (
	"fmt"
	"math"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
)

// CalculateLeasePackage 从 Resource 当前权威价格计算新 Lease 的单价、总价和固定租期秒数。
// 该函数只接收显式快照，不读取 KV、Bank 或墙钟，保证原生 Msg、Genesis 与测试使用同一套整数规则。
func CalculateLeasePackage(
	resource ResourceListing,
	params Params,
	billingPeriod string,
	periodCount uint32,
) (unitPrice sdk.Coin, totalPrice sdk.Coin, termSeconds int64, err error) {
	if periodCount == 0 {
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidRequest.Wrap("period_count must be positive")
	}

	var (
		baseTermSeconds int64
		maxPeriodCount  uint32
	)
	switch billingPeriod {
	case BillingPeriodMonth:
		unitPrice = resource.MonthlyPriceUor
		baseTermSeconds = MonthTermSeconds
		maxPeriodCount = params.MaxMonthPeriodCount
	case BillingPeriodYear:
		unitPrice = resource.YearlyPriceUor
		baseTermSeconds = YearTermSeconds
		maxPeriodCount = params.MaxYearPeriodCount
	default:
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidBillingPeriod.Wrapf(
			"billing_period must be %q or %q",
			BillingPeriodMonth,
			BillingPeriodYear,
		)
	}

	if maxPeriodCount == 0 {
		// 治理上限为零属于无效 Params，不能解释成“不设上限”，否则不同入口会形成不一致共识语义。
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidRequest.Wrap("billing period governance limit must be positive")
	}
	if periodCount > maxPeriodCount {
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidRequest.Wrapf(
			"period_count %d exceeds %s limit %d",
			periodCount,
			billingPeriod,
			maxPeriodCount,
		)
	}
	if err := amount.ValidatePositiveUORCoin("unit_price_uor", unitPrice); err != nil {
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidRequest.Wrap(err.Error())
	}

	count := int64(periodCount)
	if baseTermSeconds <= 0 || count > math.MaxInt64/baseTermSeconds {
		// 时间字段最终写入 int64 Unix 秒；显式检查避免未来调整套餐常量或 wire 类型后静默回绕。
		return sdk.Coin{}, sdk.Coin{}, 0, ErrInvalidRequest.Wrap("lease term seconds overflow")
	}
	termSeconds = baseTermSeconds * count

	// sdkmath.Int 使用任意精度整数；金额不能先转换为 uint64 再乘周期数。
	totalAmount := unitPrice.Amount.Mul(sdkmath.NewIntFromUint64(uint64(periodCount)))
	totalPrice = sdk.NewCoin(amount.BaseDenom, totalAmount)
	return unitPrice, totalPrice, termSeconds, nil
}

// CalculateActivationDeadline 计算 created Lease 的绝对激活截止时间并拒绝 int64 回绕。
func CalculateActivationDeadline(createdAt int64, activationTimeoutSeconds uint64) (int64, error) {
	if createdAt < 0 {
		return 0, ErrInvalidRequest.Wrap("created_at must not be negative")
	}
	if activationTimeoutSeconds == 0 || activationTimeoutSeconds > math.MaxInt64 {
		return 0, ErrInvalidRequest.Wrap("activation_timeout_seconds is outside int64 range")
	}
	timeout := int64(activationTimeoutSeconds)
	if createdAt > math.MaxInt64-timeout {
		return 0, ErrInvalidRequest.Wrap("activation_deadline overflow")
	}
	return createdAt + timeout, nil
}

// CalculateLeaseEndAt 计算激活后的绝对结束时间并拒绝 int64 回绕。
func CalculateLeaseEndAt(startAt int64, termSeconds int64) (int64, error) {
	if startAt < 0 {
		return 0, ErrInvalidRequest.Wrap("start_at must not be negative")
	}
	if termSeconds <= 0 {
		return 0, ErrInvalidRequest.Wrap("term_seconds must be positive")
	}
	if startAt > math.MaxInt64-termSeconds {
		return 0, ErrInvalidRequest.Wrap("end_at overflow")
	}
	return startAt + termSeconds, nil
}

// ValidateLeaseFinancialState 校验激活全额直付协议下单条 Lease 的静态资金守恒。
// 该函数不读取 Resource 当前收款地址、模块余额或当前时间，避免外部可变状态修补创建时固化的付款事实。
func ValidateLeaseFinancialState(lease LeaseRecord) error {
	if err := amount.ValidatePositiveUORCoin("total_price_uor", lease.TotalPriceUor); err != nil {
		return ErrInternal.Wrap(err.Error())
	}
	if err := amount.ValidateNonNegativeUORCoin("paid_out_uor", lease.PaidOutUor); err != nil {
		return ErrInternal.Wrap(err.Error())
	}
	if err := amount.ValidateNonNegativeUORCoin("refunded_uor", lease.RefundedUor); err != nil {
		return ErrInternal.Wrap(err.Error())
	}
	transferred := lease.PaidOutUor.Amount.Add(lease.RefundedUor.Amount)
	if transferred.GT(lease.TotalPriceUor.Amount) {
		return ErrInternal.Wrapf(
			"paid_out_uor plus refunded_uor %s exceeds total_price_uor %s",
			transferred,
			lease.TotalPriceUor.Amount,
		)
	}

	switch lease.Status {
	case LeaseStatusCreated:
		if lease.StartAt != 0 || lease.EndAt != 0 {
			return ErrInternal.Wrap("created lease start_at and end_at must be zero")
		}
		if !lease.PaidOutUor.IsZero() || !lease.RefundedUor.IsZero() {
			return ErrInternal.Wrap("created lease paid_out_uor and refunded_uor must be zero")
		}
	case LeaseStatusActive, LeaseStatusExpired:
		if err := validateActivatedLeaseWindow(lease); err != nil {
			return err
		}
		if !lease.PaidOutUor.Equal(lease.TotalPriceUor) || !lease.RefundedUor.IsZero() {
			return ErrInternal.Wrapf(
				"%s lease must be fully paid and must not be refunded",
				lease.Status,
			)
		}
	case LeaseStatusCancelled:
		if lease.StartAt == 0 {
			if lease.EndAt != 0 {
				return ErrInternal.Wrap("pre-activation cancelled lease end_at must be zero")
			}
			if !lease.PaidOutUor.IsZero() || !lease.RefundedUor.Equal(lease.TotalPriceUor) {
				return ErrInternal.Wrap("cancelled lease before activation must be fully refunded and not paid")
			}
		} else {
			if err := validateActivatedLeaseWindow(lease); err != nil {
				return err
			}
			if !lease.PaidOutUor.Equal(lease.TotalPriceUor) || !lease.RefundedUor.IsZero() {
				return ErrInternal.Wrap("cancelled lease after activation must be fully paid and not refunded")
			}
		}
	default:
		return ErrInvalidState.Wrapf("invalid lease status %q", lease.Status)
	}
	return nil
}

// validateActivatedLeaseWindow 确认 active 或已激活终态的时间快照没有被篡改。
func validateActivatedLeaseWindow(lease LeaseRecord) error {
	if lease.StartAt <= 0 {
		return ErrInternal.Wrap("activated lease start_at must be positive")
	}
	expectedEndAt, err := CalculateLeaseEndAt(lease.StartAt, lease.TermSeconds)
	if err != nil {
		return ErrInternal.Wrap(fmt.Sprintf("invalid activated lease window: %v", err))
	}
	if lease.EndAt != expectedEndAt {
		return ErrInternal.Wrapf(
			"activated lease end_at %d must equal start_at plus term_seconds %d",
			lease.EndAt,
			expectedEndAt,
		)
	}
	return nil
}
