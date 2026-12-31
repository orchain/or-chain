package keeper

import (
	"context"
	"fmt"
	"strconv"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"orchain/x/ortokenomics/types"
)

// BurnCollectedGasFees 在下一块开始时处理上一块的净 OR Gas 费：80% 销毁，20% 给超级节点。
// Cosmos EVM 已在交易执行期间退回未用 Gas，这里只处理实际留在 FeeCollector 的 MintDenom。
// 待分配的 20% 使用现有 ortokenomics 模块账户保管，银行余额就是资金来源，不新增第二套账本。
// 使用独立缓存保证销毁、转账和奖励负债一起成功或一起回滚，错误时不留下部分资金变化或事件。
func (k Keeper) BurnCollectedGasFees(ctx context.Context) error {
	cacheCtx, write := sdk.UnwrapSDKContext(ctx).CacheContext()
	params, err := k.Params.Get(cacheCtx)
	if err != nil {
		return fmt.Errorf("read tokenomics params before gas fee burn: %w", err)
	}
	feeCollector := authtypes.NewModuleAddress(authtypes.FeeCollectorName)
	collected := k.bankKeeper.GetBalance(cacheCtx, feeCollector, params.MintDenom)

	// Gas 分账属于整条链的共识规则：新 Genesis 第 1 块产生的净费在第 2 块开始时也按 80%/20% 处理。
	// 不按区块高度或链 ID 回退到旧规则；旧历史数据不能用这个新二进制重新执行。
	if collected.Amount.IsPositive() {
		// 全程整数计算：销毁额向下取整，其余进入 20% 奖励池。
		// 不足 1 uor 的销毁尾数归奖励池；节点分配的整数尾差则留在池内结转，不会多销毁。
		burnAmount := collected.Amount.MulRaw(4).QuoRaw(5)
		rewardAmount := collected.Amount.Sub(burnAmount)
		if err := k.burnGasCoins(cacheCtx, sdk.NewCoin(collected.Denom, burnAmount)); err != nil {
			return err
		}
		if rewardAmount.IsPositive() {
			coins := sdk.NewCoins(sdk.NewCoin(collected.Denom, rewardAmount))
			if err := k.bankKeeper.SendCoinsFromModuleToModule(cacheCtx, authtypes.FeeCollectorName, types.ModuleName, coins); err != nil {
				return fmt.Errorf("reserve supernode gas fees: %w", err)
			}
		}
		emitTokenomicsEvent(cacheCtx, "ortokenomics_gas_fee_split",
			sdk.NewAttribute("denom", collected.Denom),
			sdk.NewAttribute("collected_uor", collected.Amount.String()),
			sdk.NewAttribute("burned_uor", burnAmount.String()),
			sdk.NewAttribute("reserved_uor", rewardAmount.String()),
		)
	}
	// 没有新手续费也要检查旧余额：之前无合格节点的 20% 可以在节点达到门槛后正常释放。
	if err := k.distributePendingGasFees(cacheCtx, params.MintDenom); err != nil {
		return err
	}
	write()
	return nil
}

// burnGasCoins 只销毁正数 OR Gas，并保留原有销毁事件供索引器追踪实际供应减少。
// 例如净费为 1 uor 时，80% 向下取整为 0，不应调用 BankKeeper 发起空销毁。
func (k Keeper) burnGasCoins(ctx context.Context, coins sdk.Coin) error {
	if !coins.Amount.IsPositive() {
		return nil
	}
	if err := k.bankKeeper.BurnCoins(ctx, authtypes.FeeCollectorName, sdk.NewCoins(coins)); err != nil {
		return fmt.Errorf("burn collected gas fees: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_gas_fee_burned",
		sdk.NewAttribute("denom", coins.Denom),
		sdk.NewAttribute("amount_uor", coins.Amount.String()),
	)
	return nil
}

// gasFeeRecipient 绑定上一块的共识权重和块开始时的验证人状态，避免分配时混入未出现在共识集合的节点。
type gasFeeRecipient struct {
	validator stakingtypes.Validator
	power     math.Int
	amount    math.Int
}

// distributePendingGasFees 仅在总有效质押达到 102,400,000 OR 的 Bonded、未 Jail 节点之间分配。
// 权重复用标准出块奖励的上一块 VoteInfos.Power；与 SDK 一致，不根据某一块是否签名再次改变份额。
// 先计算整数份额、转入有真实资金承接的 Distribution，再调用 SDK 计算佣金和委托奖励。
func (k Keeper) distributePendingGasFees(ctx sdk.Context, denom string) error {
	pool := authtypes.NewModuleAddress(types.ModuleName)
	pending := k.bankKeeper.GetBalance(ctx, pool, denom)
	if !pending.Amount.IsPositive() {
		return nil
	}
	threshold, _ := math.NewIntFromString(types.GasRewardThresholdUor)
	totalPower := math.ZeroInt()
	recipients := make([]gasFeeRecipient, 0, len(ctx.VoteInfos()))
	for _, vote := range ctx.VoteInfos() {
		if vote.Validator.Power <= 0 {
			continue
		}
		validator, err := k.stakingKeeper.GetValidatorByConsAddr(ctx, sdk.ConsAddress(vote.Validator.Address))
		if err != nil {
			return fmt.Errorf("read gas reward validator by consensus address: %w", err)
		}
		if !validator.IsBonded() || validator.Jailed || validator.Tokens.LT(threshold) {
			continue
		}
		power := math.NewInt(vote.Validator.Power)
		totalPower = totalPower.Add(power)
		recipients = append(recipients, gasFeeRecipient{validator: validator, power: power})
	}
	if !totalPower.IsPositive() {
		// 没有合格节点时整笔余额原地保留，不交给标准全体节点分配，也不改变 80% 销毁比例。
		return nil
	}

	distributed := math.ZeroInt()
	for index := range recipients {
		// 先乘后除，避免提前截断权重比例；math.Int 防止大额质押或权重累计溢出 int64。
		recipients[index].amount = pending.Amount.Mul(recipients[index].power).Quo(totalPower)
		distributed = distributed.Add(recipients[index].amount)
	}
	if !distributed.IsPositive() {
		return nil
	}
	coins := sdk.NewCoins(sdk.NewCoin(denom, distributed))
	if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, distrtypes.ModuleName, coins); err != nil {
		return fmt.Errorf("fund supernode gas fee rewards: %w", err)
	}
	for _, recipient := range recipients {
		if !recipient.amount.IsPositive() {
			continue
		}
		reward := sdk.NewDecCoinsFromCoins(sdk.NewCoin(denom, recipient.amount))
		if err := k.distributionKeeper.AllocateTokensToValidator(ctx, recipient.validator, reward); err != nil {
			return fmt.Errorf("allocate supernode gas fee reward: %w", err)
		}
	}
	emitTokenomicsEvent(ctx, "ortokenomics_gas_fee_distributed",
		sdk.NewAttribute("denom", denom),
		sdk.NewAttribute("amount_uor", distributed.String()),
		sdk.NewAttribute("pending_uor", pending.Amount.Sub(distributed).String()),
		sdk.NewAttribute("eligible_validators", strconv.Itoa(len(recipients))),
	)
	return nil
}

// ProcessBlock 固定资金顺序：先完成上一块 Gas 的销毁、超级节点分配，再增发本块奖励。
// Gas 20% 直接进入标准 Distribution，不能留在 FeeCollector 混入全体节点的出块奖励。
// 预约退出在目标块 EndBlock、标准 Staking EndBlock 之前执行，目标块仍使用块开始时的有效质押。
func (k Keeper) ProcessBlock(ctx context.Context) error {
	if err := k.BurnCollectedGasFees(ctx); err != nil {
		return err
	}
	return k.ProcessBlockRewards(ctx)
}
