package cmd

import (
	"testing"

	"cosmossdk.io/math"
	"github.com/stretchr/testify/require"
)

func TestDefaultValidatorCommissionRatesUseProductionSafeDefaults(t *testing.T) {
	rates := defaultValidatorCommissionRates()

	// 验证者初始佣金为 30%，最高 30%，链上策略每 7 天最多调整 2 个百分点。
	// 例如产生 100 OR 委托奖励时，验证者初始收取 30 OR，委托人合计获得剩余 70 OR。
	require.True(t, rates.Rate.Equal(math.LegacyMustNewDecFromStr("0.30")))
	require.True(t, rates.MaxRate.Equal(math.LegacyMustNewDecFromStr("0.30")))
	require.True(t, rates.MaxChangeRate.Equal(math.LegacyMustNewDecFromStr("0.02")))
}
