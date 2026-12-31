package keeper

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	"github.com/stretchr/testify/require"

	"orchain/x/ortokenomics/types"
)

func TestCalculateReferenceRewardUsesSquareRootCurve(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)
	baseReward, ok := math.NewIntFromString(params.BaseEpochRewardUor)
	require.True(t, ok)

	tests := []struct {
		name       string
		units      int64
		multiplier int64
	}{
		{name: "零质押", units: 0, multiplier: 0},
		{name: "一个单位", units: 1, multiplier: 1},
		{name: "四个单位", units: 4, multiplier: 2},
		{name: "一百个单位", units: 100, multiplier: 10},
		{name: "一万个单位", units: 10_000, multiplier: 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			minted, remainder, err := CalculateReferenceReward(
				params,
				stakeUnit.MulRaw(tt.units),
				192*time.Second,
				math.ZeroInt(),
			)
			require.NoError(t, err)
			require.Equal(t, baseReward.MulRaw(tt.multiplier), minted)
			require.True(t, remainder.IsZero())
		})
	}
}

func TestCalculateReferenceRewardIsIndependentOfBlockCadence(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)
	stake := stakeUnit.MulRaw(100)

	oneSecondMint, oneSecondRemainder := accumulateReward(t, params, stake, time.Second, 192)
	halfSecondMint, halfSecondRemainder := accumulateReward(t, params, stake, 500*time.Millisecond, 384)

	require.Equal(t, oneSecondMint, halfSecondMint)
	require.Equal(t, oneSecondRemainder, halfSecondRemainder)
}

func TestCalculateReferenceRewardCarriesRemainderAcrossBlocks(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)

	fullMint, fullRemainder, err := CalculateReferenceReward(params, stakeUnit, 192*time.Second, math.ZeroInt())
	require.NoError(t, err)

	partialMint, partialRemainder := accumulateReward(t, params, stakeUnit, time.Second, 192)
	require.Equal(t, fullMint, partialMint)
	require.Equal(t, fullRemainder, partialRemainder)
}

func TestCalculateReferenceRewardKeepsFractionalRewardUnits(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)

	// 2.6 个奖励单位等于 2,662,400 OR。链上必须直接计算 sqrt(2.6)，
	// 不能向下按 2 个单位少发，也不能向上按 3 个单位多发。
	stake := stakeUnit.MulRaw(26).QuoRaw(10)
	minted, remainder, err := CalculateReferenceReward(params, stake, 192*time.Second, math.ZeroInt())
	require.NoError(t, err)
	require.Equal(t, "208855839276760760947", minted.String())
	require.True(t, remainder.IsPositive(), "不足 1 uor 的确定性尾数必须结转，不能静默丢弃")
}

func TestCalculateReferenceRewardUsesAllStakeAboveOneUnit(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)
	baseReward, ok := math.NewIntFromString(params.BaseEpochRewardUor)
	require.True(t, ok)

	// 一个 Cosmos Validator 可以承载多个有效奖励单位；奖励输入使用全网 TotalBondedTokens，
	// 不会把单个 Validator 的有效余额封顶在 1 个单位。这里用 16 个单位获得精确的 4 倍基础奖励，
	// 若未来误加“每 Validator 最多 1 单位”上限，本测试会立即失败。
	minted, remainder, err := CalculateReferenceReward(params, stakeUnit.MulRaw(16), 192*time.Second, math.ZeroInt())
	require.NoError(t, err)
	require.Equal(t, baseReward.MulRaw(4), minted)
	require.True(t, remainder.IsZero())
}

func TestCalculateReferenceRewardRejectsNegativeElapsedTime(t *testing.T) {
	params := types.DefaultParams()
	stakeUnit, ok := math.NewIntFromString(params.StakeUnitUor)
	require.True(t, ok)

	_, _, err := CalculateReferenceReward(params, stakeUnit, -time.Second, math.ZeroInt())
	require.ErrorContains(t, err, "elapsed")
}

func accumulateReward(t *testing.T, params types.Params, stake math.Int, elapsed time.Duration, blocks int) (math.Int, math.Int) {
	t.Helper()
	total := math.ZeroInt()
	remainder := math.ZeroInt()
	for range blocks {
		minted, nextRemainder, err := CalculateReferenceReward(params, stake, elapsed, remainder)
		require.NoError(t, err)
		total = total.Add(minted)
		remainder = nextRemainder
	}
	return total, remainder
}
