package types_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/x/registry/types"
)

// TestValidateAgentBillingRejectsEmptyMode 锁定开发阶段不保留旧空模式兼容，所有目录记录都必须显式选择 fixed 或 token。
func TestValidateAgentBillingRejectsEmptyMode(t *testing.T) {
	err := types.ValidateAgentBilling(
		"",
		testUOR(10),
		amount.ZeroUORCoin(),
		amount.ZeroUORCoin(),
		amount.ZeroUORCoin(),
		0,
	)

	require.EqualError(t, err, "billing_mode must be fixed or token")
	require.Empty(t, types.NormalizeAgentBillingMode(""))
}

func TestValidateAgentBillingTokenRatesUseArbitraryPrecision(t *testing.T) {
	base := "1000000000000000000000000000000"
	inputRate := "2000000000000000000000000000000"
	outputRate := "3000000000000000000000000000000"

	// 这些费率远超 uint64，用于证明 Registry 只保存 sdk.Coin 大整数价格快照，
	// 不会因为删除单 Run 最大预算而把费率退化成 JavaScript/Go 的窄整数。
	err := types.ValidateAgentBilling(
		types.AgentBillingModeToken,
		testUOR(0),
		testUOR(base),
		testUOR(inputRate),
		testUOR(outputRate),
		1000,
	)

	require.NoError(t, err)
}

// TestValidateAgentBillingAllowsZeroTokenBase 锁定纯按量计费语义：基础费可以为零，
// 但输入、输出费率与费率单位仍提供唯一有效的用量价格。
func TestValidateAgentBillingAllowsZeroTokenBase(t *testing.T) {
	err := types.ValidateAgentBilling(
		types.AgentBillingModeToken,
		amount.ZeroUORCoin(),
		amount.ZeroUORCoin(),
		testUOR(1),
		testUOR(2),
		1000,
	)

	require.NoError(t, err)
}

// TestValidateAgentBillingRejectsAmbiguousPriceFields 锁定两种计费模式的唯一事实源：
// fixed 只允许固定价，token 只允许基础费与 token 费率，禁止同一 Agent 同时携带两套价格语义。
func TestValidateAgentBillingRejectsAmbiguousPriceFields(t *testing.T) {
	positive := testUOR(1)
	zero := amount.ZeroUORCoin()

	t.Run("token mode rejects non-zero fixed price", func(t *testing.T) {
		err := types.ValidateAgentBilling(
			types.AgentBillingModeToken,
			positive,
			positive,
			positive,
			positive,
			1,
		)

		require.EqualError(t, err, "token price_uor amount must be zero")
	})

	t.Run("fixed mode rejects non-zero token rate unit", func(t *testing.T) {
		err := types.ValidateAgentBilling(
			types.AgentBillingModeFixed,
			positive,
			zero,
			zero,
			zero,
			1,
		)

		require.EqualError(t, err, "fixed token_rate_unit must be zero")
	})
}
