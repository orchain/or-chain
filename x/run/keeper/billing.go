package keeper

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"cosmossdk.io/collections"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"

	"orchain/internal/amount"
	"orchain/x/run/types"
)

// GetRunUsageCharge 按 (run_id, usage_sequence) 读取一条确定性扣费流水。
// precompile 和查询层只读取主流水，不从事件或累计差值反推单笔金额。
func (k Keeper) GetRunUsageCharge(
	ctx context.Context,
	key collections.Pair[uint64, uint64],
) (types.RunUsageCharge, error) {
	charge, err := k.RunUsageCharges.Get(ctx, key)
	if errors.Is(err, collections.ErrNotFound) {
		return types.RunUsageCharge{}, types.ErrRunNotFound.Wrapf(
			"charge for run_id %d usage_sequence %d",
			key.K1(),
			key.K2(),
		)
	}
	if err != nil {
		return types.RunUsageCharge{}, err
	}
	if charge.RunId != key.K1() || charge.UsageSequence != key.K2() {
		return types.RunUsageCharge{}, types.ErrInternal.Wrap("run usage charge key/value mismatch")
	}
	return charge, nil
}

// CalculateTokenCumulativeCharge 按 Run 价格快照计算累计 Token 费用。
// 输入与输出先加权求和，再统一向上取整一次；基础费只在累计结果中出现一次。
func CalculateTokenCumulativeCharge(run types.Run, cumulativeInputTokens uint64, cumulativeOutputTokens uint64) (sdk.Coin, error) {
	// Token 模式允许纯按量计费，因此基础费可以为规范 0uor；
	// 输入和输出费率仍必须为正，保证任何非零用量都会产生正费用。
	if err := amount.ValidateNonNegativeUORCoin("base_uor", run.BaseUor); err != nil {
		return sdk.Coin{}, types.ErrInvalidAmount.Wrap(err.Error())
	}
	for _, field := range []struct {
		label string
		coin  sdk.Coin
	}{
		{label: "input_token_rate_uor", coin: run.InputTokenRateUor},
		{label: "output_token_rate_uor", coin: run.OutputTokenRateUor},
	} {
		if err := amount.ValidatePositiveUORCoin(field.label, field.coin); err != nil {
			return sdk.Coin{}, types.ErrInvalidAmount.Wrap(err.Error())
		}
	}
	if run.TokenRateUnit == 0 {
		return sdk.Coin{}, types.ErrInvalidAmount.Wrap("token_rate_unit must be positive")
	}

	inputWeighted, err := run.InputTokenRateUor.Amount.SafeMul(sdkmath.NewIntFromUint64(cumulativeInputTokens))
	if err != nil {
		return sdk.Coin{}, types.ErrOverflow.Wrapf("input token charge overflow: %v", err)
	}
	outputWeighted, err := run.OutputTokenRateUor.Amount.SafeMul(sdkmath.NewIntFromUint64(cumulativeOutputTokens))
	if err != nil {
		return sdk.Coin{}, types.ErrOverflow.Wrapf("output token charge overflow: %v", err)
	}
	weighted, err := inputWeighted.SafeAdd(outputWeighted)
	if err != nil {
		return sdk.Coin{}, types.ErrOverflow.Wrapf("weighted token charge overflow: %v", err)
	}
	unit := sdkmath.NewIntFromUint64(run.TokenRateUnit)
	tokenFee, err := weighted.SafeQuo(unit)
	if err != nil {
		return sdk.Coin{}, types.ErrInvalidAmount.Wrapf("invalid token_rate_unit: %v", err)
	}
	remainder, err := weighted.SafeMod(unit)
	if err != nil {
		return sdk.Coin{}, types.ErrInvalidAmount.Wrapf("invalid token_rate_unit: %v", err)
	}
	if !remainder.IsZero() {
		tokenFee, err = tokenFee.SafeAdd(sdkmath.OneInt())
		if err != nil {
			return sdk.Coin{}, types.ErrOverflow.Wrapf("rounded token charge overflow: %v", err)
		}
	}
	cumulative, err := run.BaseUor.Amount.SafeAdd(tokenFee)
	if err != nil {
		return sdk.Coin{}, types.ErrOverflow.Wrapf("cumulative token charge overflow: %v", err)
	}
	return sdk.NewCoin(amount.BaseDenom, cumulative), nil
}

// calculateTokenChargeDelta 返回新累计费用和相对 Run 已扣金额的增量。
func calculateTokenChargeDelta(
	run types.Run,
	cumulativeInputTokens uint64,
	cumulativeOutputTokens uint64,
) (sdk.Coin, sdk.Coin, error) {
	if cumulativeInputTokens < run.InputTokens || cumulativeOutputTokens < run.OutputTokens {
		return sdk.Coin{}, sdk.Coin{}, types.ErrInvalidRequest.Wrap("cumulative token usage cannot decrease")
	}
	cumulative, err := CalculateTokenCumulativeCharge(run, cumulativeInputTokens, cumulativeOutputTokens)
	if err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}
	if cumulative.Amount.LT(run.ChargedUor.Amount) {
		return sdk.Coin{}, sdk.Coin{}, types.ErrInternal.Wrap("calculated cumulative charge is lower than stored charged_uor")
	}
	delta := sdk.NewCoin(amount.BaseDenom, cumulative.Amount.Sub(run.ChargedUor.Amount))
	return cumulative, delta, nil
}

// applyRunCharge 原子执行 creator 到 payee 的直接转账、授权累计、Run 累计和消费流水写入。
// Bank 转账与所有状态更新都运行在同一 BaseApp 交易缓存中；
// 任一环节失败时整笔 Cosmos 交易回滚，不会留下部分资金变化或部分计费事实。
func (k Keeper) applyRunCharge(
	ctx context.Context,
	run types.Run,
	usageSequence uint64,
	cumulativeInputTokens uint64,
	cumulativeOutputTokens uint64,
	resultHash string,
	delta sdk.Coin,
) (types.Run, error) {
	if err := amount.ValidatePositiveUORCoin("delta_charge_uor", delta); err != nil {
		return types.Run{}, types.ErrInvalidAmount.Wrap(err.Error())
	}
	authorization, err := k.requireCurrentAuthorization(ctx, run.Creator, run.AuthorizationId)
	if err != nil {
		return types.Run{}, err
	}
	if authorization.Owner != run.Creator {
		return types.Run{}, types.ErrInternal.Wrap("run creator does not match authorization owner")
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	if status := AuthorizationStatus(authorization, now); status != types.AuthorizationStatusActive {
		return types.Run{}, types.ErrAuthorizationInactive.Wrapf("authorization is %s", status)
	}
	remaining, err := authorizationRemaining(authorization)
	if err != nil {
		return types.Run{}, err
	}
	if remaining.Amount.LT(delta.Amount) {
		return types.Run{}, types.ErrInsufficientBalance.Wrap("authorization remaining_uor is insufficient")
	}
	if err := k.requireBankKeeper(); err != nil {
		return types.Run{}, err
	}
	ownerBytes, err := k.addressCodec.StringToBytes(run.Creator)
	if err != nil {
		return types.Run{}, types.ErrInternal.Wrapf("invalid stored run creator: %v", err)
	}
	payeeBytes, err := k.addressCodec.StringToBytes(run.Payee)
	if err != nil {
		return types.Run{}, types.ErrInternal.Wrapf("invalid stored run payee: %v", err)
	}
	ownerAddress := sdk.AccAddress(ownerBytes)
	if k.bankKeeper.SpendableCoins(ctx, ownerAddress).AmountOf(amount.BaseDenom).LT(delta.Amount) {
		return types.Run{}, types.ErrInsufficientBalance.Wrap("wallet spendable uor is insufficient")
	}
	chargeKey := collections.Join(run.RunId, usageSequence)
	exists, err := k.RunUsageCharges.Has(ctx, chargeKey)
	if err != nil {
		return types.Run{}, err
	}
	if exists {
		return types.Run{}, types.ErrUsageAlreadyRecorded.Wrapf(
			"run_id %d usage_sequence %d",
			run.RunId,
			usageSequence,
		)
	}

	coins := sdk.NewCoins(delta)
	// creator 与 payee 分别来自授权 owner 和 Run 创建时固化的 payee 快照。
	// 这里只产生一笔 x/bank 转账，不注册也不依赖 Run 资金模块账户。
	if err := k.bankKeeper.SendCoins(ctx, ownerAddress, sdk.AccAddress(payeeBytes), coins); err != nil {
		if errors.Is(err, sdkerrors.ErrInsufficientFunds) || types.ErrInsufficientBalance.Is(err) {
			return types.Run{}, types.ErrInsufficientBalance.Wrapf("failed to debit owner wallet: %v", err)
		}
		return types.Run{}, types.ErrInternal.Wrapf("failed to transfer run charge directly to payee: %v", err)
	}

	newAuthorizationSpent, err := authorization.SpentUor.Amount.SafeAdd(delta.Amount)
	if err != nil {
		return types.Run{}, types.ErrOverflow.Wrapf("authorization spent_uor overflow: %v", err)
	}
	newRunCharged, err := run.ChargedUor.Amount.SafeAdd(delta.Amount)
	if err != nil {
		return types.Run{}, types.ErrOverflow.Wrapf("run charged_uor overflow: %v", err)
	}
	authorization.SpentUor = sdk.NewCoin(amount.BaseDenom, newAuthorizationSpent)
	authorization.UpdatedAt = now.Unix()
	run.ChargedUor = sdk.NewCoin(amount.BaseDenom, newRunCharged)
	run.InputTokens = cumulativeInputTokens
	run.OutputTokens = cumulativeOutputTokens
	if usageSequence > 0 {
		run.LastUsageSequence = usageSequence
	}
	run.UpdatedAt = now.Unix()

	charge := types.RunUsageCharge{
		AuthorizationId:        authorization.AuthorizationId,
		RunId:                  run.RunId,
		UsageSequence:          usageSequence,
		ChargedUor:             delta,
		RunChargedUor:          run.ChargedUor,
		AuthorizationSpentUor:  authorization.SpentUor,
		CumulativeInputTokens:  cumulativeInputTokens,
		CumulativeOutputTokens: cumulativeOutputTokens,
		ResultHash:             strings.ToLower(strings.TrimSpace(resultHash)),
		ChargedAt:              now.Unix(),
	}
	if err := k.Authorizations.Set(ctx, authorization.AuthorizationId, authorization); err != nil {
		return types.Run{}, err
	}
	if err := k.SetRun(ctx, run); err != nil {
		return types.Run{}, err
	}
	if err := k.RunUsageCharges.Set(ctx, chargeKey, charge); err != nil {
		return types.Run{}, err
	}
	indexKey := collections.Join(authorization.AuthorizationId, chargeKey)
	if err := k.AuthorizationChargeIndex.Set(ctx, indexKey); err != nil {
		return types.Run{}, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeRunUsageCharged,
			sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(authorization.AuthorizationId, 10)),
			sdk.NewAttribute(types.AttributeKeyRunID, strconv.FormatUint(run.RunId, 10)),
			sdk.NewAttribute(types.AttributeKeyUsageSequence, strconv.FormatUint(usageSequence, 10)),
			sdk.NewAttribute(types.AttributeKeyChargedUOR, delta.Amount.String()),
			sdk.NewAttribute(types.AttributeKeyRunChargedUOR, run.ChargedUor.Amount.String()),
			sdk.NewAttribute(types.AttributeKeySpentUOR, authorization.SpentUor.Amount.String()),
			sdk.NewAttribute(types.AttributeKeyPayee, run.Payee),
		),
	)
	return run, nil
}
