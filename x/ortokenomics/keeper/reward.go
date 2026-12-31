package keeper

import (
	"context"
	"fmt"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"orchain/x/ortokenomics/types"
)

const issuanceYear = 365 * 24 * time.Hour

// ProcessBlockRewards 按当前区块共识时间平滑增发，并把奖励转入标准 FeeCollector。
func (k Keeper) ProcessBlockRewards(ctx context.Context) error {
	params, err := k.Params.Get(ctx)
	if err != nil {
		return fmt.Errorf("read tokenomics params: %w", err)
	}
	state, err := k.RewardState.Get(ctx)
	if err != nil {
		return fmt.Errorf("read reward state: %w", err)
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	if now.UnixNano() < 0 {
		return fmt.Errorf("block consensus time must not be negative")
	}

	currentSupply := k.bankKeeper.GetSupply(ctx, params.MintDenom).Amount
	if state.CurrentYearStartUnix == 0 {
		state.CurrentYearStartUnix = now.Unix()
		state.YearStartSupplyUor = currentSupply.String()
		state.MintedThisYearUor = "0"
	}
	rollIssuanceYear(&state, now, currentSupply)

	// 首块、暂停期和暂停恢复首块只更新游标；不为没有安全服务的时间补发奖励。
	if params.Paused {
		state.LastRewardTimeUnixNano = 0
		state.Remainder = "0"
		return k.RewardState.Set(ctx, state)
	}
	if state.LastRewardTimeUnixNano == 0 {
		state.LastRewardTimeUnixNano = now.UnixNano()
		state.Remainder = "0"
		return k.RewardState.Set(ctx, state)
	}

	elapsedNanos := now.UnixNano() - state.LastRewardTimeUnixNano
	if elapsedNanos <= 0 || elapsedNanos >= int64(time.Duration(params.RewardEpochSeconds)*time.Second) {
		// 时间倒退或停机达到一个奖励周期时，从当前块重新计时且不补发。
		state.LastRewardTimeUnixNano = now.UnixNano()
		state.Remainder = "0"
		return k.RewardState.Set(ctx, state)
	}

	stakingParams, err := k.stakingKeeper.GetParams(ctx)
	if err != nil {
		return fmt.Errorf("read total bonded stake: %w", err)
	}
	// SDK 0.54 移除 TotalBondedTokens；原实现就是按 BondDenom 读取 bonded pool 余额，奖励公式不变。
	bondedStake := k.bankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(stakingtypes.BondedPoolName), stakingParams.BondDenom).Amount
	if !bondedStake.IsPositive() {
		state.LastRewardTimeUnixNano = now.UnixNano()
		state.Remainder = "0"
		return k.RewardState.Set(ctx, state)
	}
	remainder, ok := math.NewIntFromString(state.Remainder)
	if !ok {
		return fmt.Errorf("invalid reward remainder %q", state.Remainder)
	}
	mintAmount, nextRemainder, err := CalculateReferenceReward(params, bondedStake, time.Duration(elapsedNanos), remainder)
	if err != nil {
		return err
	}

	capAmount, mintedThisYear, err := annualAllowance(params, state)
	if err != nil {
		return err
	}
	remainingCap := capAmount.Sub(mintedThisYear)
	if !remainingCap.IsPositive() {
		mintAmount = math.ZeroInt()
	} else if mintAmount.GT(remainingCap) {
		mintAmount = remainingCap
		// 被年度上限截断的公式余数不再结转，避免下一年度重复计算已被截断的奖励。
		nextRemainder = math.ZeroInt()
	}

	if mintAmount.IsPositive() {
		coins := sdk.NewCoins(sdk.NewCoin(params.MintDenom, mintAmount))
		if err := k.bankKeeper.MintCoins(ctx, types.ModuleName, coins); err != nil {
			return fmt.Errorf("mint OR validator reward: %w", err)
		}
		if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, authtypes.FeeCollectorName, coins); err != nil {
			return fmt.Errorf("send OR validator reward to fee collector: %w", err)
		}
		mintedThisYear = mintedThisYear.Add(mintAmount)
		emitTokenomicsEvent(ctx, "ortokenomics_reward_minted",
			sdk.NewAttribute("amount_uor", mintAmount.String()),
			sdk.NewAttribute("minted_this_year_uor", mintedThisYear.String()),
		)
	}

	state.LastRewardTimeUnixNano = now.UnixNano()
	state.MintedThisYearUor = mintedThisYear.String()
	state.Remainder = nextRemainder.String()
	return k.RewardState.Set(ctx, state)
}

// rollIssuanceYear 按 Genesis 周年滚动发行年度，不使用自然年。
func rollIssuanceYear(state *types.RewardState, now time.Time, supply math.Int) {
	start := time.Unix(state.CurrentYearStartUnix, 0)
	if now.Before(start.Add(issuanceYear)) {
		return
	}
	years := int64(now.Sub(start) / issuanceYear)
	state.CurrentYearStartUnix = start.Add(time.Duration(years) * issuanceYear).Unix()
	state.YearStartSupplyUor = supply.String()
	state.MintedThisYearUor = "0"
	state.Remainder = "0"
}

// annualAllowance 返回当前年度的最大发行额及已发行额。
func annualAllowance(params types.Params, state types.RewardState) (math.Int, math.Int, error) {
	yearStartSupply, ok := math.NewIntFromString(state.YearStartSupplyUor)
	if !ok || yearStartSupply.IsNegative() {
		return math.Int{}, math.Int{}, fmt.Errorf("invalid year start supply %q", state.YearStartSupplyUor)
	}
	minted, ok := math.NewIntFromString(state.MintedThisYearUor)
	if !ok || minted.IsNegative() {
		return math.Int{}, math.Int{}, fmt.Errorf("invalid minted this year %q", state.MintedThisYearUor)
	}
	capRate, err := math.LegacyNewDecFromStr(params.AnnualMintCap)
	if err != nil {
		return math.Int{}, math.Int{}, fmt.Errorf("invalid annual mint cap: %w", err)
	}
	return capRate.MulInt(yearStartSupply).TruncateInt(), minted, nil
}
