package keeper_test

import (
	"math"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	runtypes "orchain/x/run/types"
)

func TestCalculateTokenCumulativeChargeAggregatesBeforeSingleRounding(t *testing.T) {
	run := runtypes.Run{
		BillingMode:        registrytypes.AgentBillingModeToken,
		BaseUor:            testUOR(1),
		InputTokenRateUor:  testUOR(600),
		OutputTokenRateUor: testUOR(600),
		TokenRateUnit:      1_000,
	}

	charge, err := keeper.CalculateTokenCumulativeCharge(run, 1, 1)
	require.NoError(t, err)
	// 加权和为 1200，统一向上取整得到 2，再加 base=1，总计 3；
	// 如果错误地分别取整会得到 1+1+1=3 个 token 费用、总计 4。
	require.True(t, charge.Equal(testUOR(3)))
}

// TestCalculateTokenCumulativeChargeAllowsZeroBase 锁定纯按量计费语义：
// 基础费为零时只结算输入、输出 Token 的合并加权费用，不得隐式增加 1uor。
func TestCalculateTokenCumulativeChargeAllowsZeroBase(t *testing.T) {
	run := runtypes.Run{
		BillingMode:        registrytypes.AgentBillingModeToken,
		BaseUor:            testUOR(0),
		InputTokenRateUor:  testUOR(100),
		OutputTokenRateUor: testUOR(200),
		TokenRateUnit:      1_000,
	}

	charge, err := keeper.CalculateTokenCumulativeCharge(run, 1_000, 500)
	require.NoError(t, err)
	// (1000*100 + 500*200) / 1000 = 200，base=0，因此累计费用必须精确为 200uor。
	require.True(t, charge.Equal(testUOR(200)))
}

func TestCalculateTokenCumulativeChargeSupportsUint64TokensAndLargeRates(t *testing.T) {
	largeRate, ok := sdkmath.NewIntFromString("100000000000000000000000000000000000000000000000000")
	require.True(t, ok)
	run := runtypes.Run{
		BillingMode:        registrytypes.AgentBillingModeToken,
		BaseUor:            testUOR(1),
		InputTokenRateUor:  sdk.NewCoin(amount.BaseDenom, largeRate),
		OutputTokenRateUor: sdk.NewCoin(amount.BaseDenom, largeRate),
		TokenRateUnit:      1,
	}

	charge, err := keeper.CalculateTokenCumulativeCharge(run, math.MaxUint64, math.MaxUint64)
	require.NoError(t, err)
	require.True(t, charge.IsPositive())
	// sdkmath.Int 使用任意精度整数；最大 uint64 用量乘大费率不能回绕或变负。
	require.True(t, charge.Amount.GT(largeRate))
}
