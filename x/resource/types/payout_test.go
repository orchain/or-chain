package types

import (
	"bytes"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
)

// payoutTestCoin 使用规范十进制字符串构造任意精度 uor，避免测试把链上金额降级成 uint64。
func payoutTestCoin(t *testing.T, value string) sdk.Coin {
	t.Helper()
	integer, ok := sdkmath.NewIntFromString(value)
	require.True(t, ok)
	return sdk.NewCoin(amount.BaseDenom, integer)
}

// payoutTestLease 构造一条总价 600uor 的静态直付租约；各测试只覆盖与目标状态相关的字段。
func payoutTestLease(t *testing.T, status string) LeaseRecord {
	t.Helper()
	// 租用人和收款人使用不同的合成地址，避免将实际业务账户写入单元测试。
	lessee, err := sdk.Bech32ifyAddressBytes("origins", bytes.Repeat([]byte{0x51}, 20))
	require.NoError(t, err)
	payee, err := sdk.Bech32ifyAddressBytes("origins", bytes.Repeat([]byte{0x52}, 20))
	require.NoError(t, err)
	total := payoutTestCoin(t, "600")
	lease := LeaseRecord{
		LeaseId:            1,
		ResourceId:         1,
		Lessee:             lessee,
		Payee:              payee,
		Status:             status,
		BillingPeriod:      BillingPeriodMonth,
		PeriodCount:        3,
		UnitPriceUor:       payoutTestCoin(t, "200"),
		TotalPriceUor:      total,
		PaidOutUor:         amount.ZeroUORCoin(),
		RefundedUor:        amount.ZeroUORCoin(),
		TermSeconds:        3 * MonthTermSeconds,
		ActivationDeadline: 200,
	}
	switch status {
	case LeaseStatusActive, LeaseStatusExpired:
		lease.StartAt = 100
		lease.EndAt = 100 + lease.TermSeconds
		lease.PaidOutUor = total
	}
	return lease
}

func TestValidateLeaseFinancialStateDirectPayoutMatrix(t *testing.T) {
	for _, status := range []string{LeaseStatusCreated, LeaseStatusActive, LeaseStatusExpired} {
		t.Run(status, func(t *testing.T) {
			require.NoError(t, ValidateLeaseFinancialState(payoutTestLease(t, status)))
		})
	}

	cancelledBeforeActivation := payoutTestLease(t, LeaseStatusCancelled)
	cancelledBeforeActivation.RefundedUor = cancelledBeforeActivation.TotalPriceUor
	require.NoError(t, ValidateLeaseFinancialState(cancelledBeforeActivation))

	cancelledAfterActivation := payoutTestLease(t, LeaseStatusCancelled)
	cancelledAfterActivation.StartAt = 100
	cancelledAfterActivation.EndAt = 100 + cancelledAfterActivation.TermSeconds
	cancelledAfterActivation.PaidOutUor = cancelledAfterActivation.TotalPriceUor
	require.NoError(t, ValidateLeaseFinancialState(cancelledAfterActivation))
}

func TestValidateLeaseFinancialStateRejectsPartialOrDoubleSettlement(t *testing.T) {
	t.Run("active lease must be fully paid", func(t *testing.T) {
		lease := payoutTestLease(t, LeaseStatusActive)
		lease.PaidOutUor = payoutTestCoin(t, "599")
		require.ErrorContains(t, ValidateLeaseFinancialState(lease), "paid")
	})

	t.Run("cancelled lease cannot be paid and refunded", func(t *testing.T) {
		lease := payoutTestLease(t, LeaseStatusCancelled)
		lease.StartAt = 100
		lease.EndAt = 100 + lease.TermSeconds
		lease.PaidOutUor = payoutTestCoin(t, "300")
		lease.RefundedUor = payoutTestCoin(t, "300")
		require.ErrorContains(t, ValidateLeaseFinancialState(lease), "cancelled")
	})

	t.Run("created lease cannot contain payout", func(t *testing.T) {
		lease := payoutTestLease(t, LeaseStatusCreated)
		lease.PaidOutUor = lease.TotalPriceUor
		require.ErrorContains(t, ValidateLeaseFinancialState(lease), "created")
	})
}
