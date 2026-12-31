package keeper

import (
	"fmt"
	"math/big"
	"time"

	"cosmossdk.io/math"

	"orchain/x/ortokenomics/types"
)

var fixedPointScale = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

// CalculateReferenceReward 按“基础奖励 × 倍率 × sqrt(质押/质押单位) × 共识时间占比”计算本次增发。
// 计算全程使用整数；不足 1 uor 的余数交给下一块，保证不同出块速度最终累计结果一致。
func CalculateReferenceReward(params types.Params, bondedStake math.Int, elapsed time.Duration, previousRemainder math.Int) (math.Int, math.Int, error) {
	if elapsed < 0 {
		return math.Int{}, math.Int{}, fmt.Errorf("elapsed time must not be negative")
	}
	if bondedStake.IsNil() || bondedStake.IsNegative() {
		return math.Int{}, math.Int{}, fmt.Errorf("bonded stake must not be negative")
	}
	if previousRemainder.IsNil() || previousRemainder.IsNegative() {
		return math.Int{}, math.Int{}, fmt.Errorf("previous remainder must not be negative")
	}
	if err := params.Validate(); err != nil {
		return math.Int{}, math.Int{}, fmt.Errorf("invalid tokenomics params: %w", err)
	}

	stakeUnit, _ := math.NewIntFromString(params.StakeUnitUor)
	baseReward, _ := math.NewIntFromString(params.BaseEpochRewardUor)
	multiplier, err := math.LegacyNewDecFromStr(params.RewardMultiplier)
	if err != nil {
		return math.Int{}, math.Int{}, fmt.Errorf("invalid reward multiplier: %w", err)
	}
	if elapsed == 0 || bondedStake.IsZero() || baseReward.IsZero() || multiplier.IsZero() {
		return math.ZeroInt(), previousRemainder, nil
	}

	// sqrt(stake/stakeUnit) 先放大 1e18 再开整数平方根，保留确定性的 18 位精度。
	squareRootInput := new(big.Int).Mul(bondedStake.BigInt(), new(big.Int).Mul(fixedPointScale, fixedPointScale))
	squareRootInput.Quo(squareRootInput, stakeUnit.BigInt())
	squareRootScaled := new(big.Int).Sqrt(squareRootInput)

	// LegacyDec 内部同样是 1e18 定点数，直接取整数表示即可参与共识整数运算。
	multiplierScaled := multiplier.BigInt()
	numerator := new(big.Int).Mul(baseReward.BigInt(), multiplierScaled)
	numerator.Mul(numerator, squareRootScaled)
	numerator.Mul(numerator, big.NewInt(elapsed.Nanoseconds()))
	numerator.Add(numerator, previousRemainder.BigInt())

	denominator := new(big.Int).Mul(fixedPointScale, fixedPointScale)
	denominator.Mul(denominator, new(big.Int).SetUint64(params.RewardEpochSeconds))
	denominator.Mul(denominator, big.NewInt(int64(time.Second)))

	minted, remainder := new(big.Int), new(big.Int)
	minted.QuoRem(numerator, denominator, remainder)
	return math.NewIntFromBigInt(minted), math.NewIntFromBigInt(remainder), nil
}
