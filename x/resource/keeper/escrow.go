package keeper

import (
	"context"
	"errors"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"orchain/internal/amount"
	"orchain/x/resource/types"
)

// escrowLiability 读取并校验 Resource 聚合托管负债。
// 仅在全新 Genesis 尚未初始化该键时按 0uor 处理；任何已存 Coin 的 denom、
// 负数或编码错误都属于链上状态损坏，不能从 Bank 余额或 Lease 当前价格反推修复。
func (k Keeper) escrowLiability(ctx context.Context) (sdk.Coin, error) {
	liability, err := k.EscrowLiabilityUor.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return amount.ZeroUORCoin(), nil
	}
	if err != nil {
		return sdk.Coin{}, types.ErrInternal.Wrapf("failed to load escrow liability: %v", err)
	}
	if err := amount.ValidateNonNegativeUORCoin("escrow_liability_uor", liability); err != nil {
		return sdk.Coin{}, types.ErrInternal.Wrap(err.Error())
	}
	return liability, nil
}

// addEscrowLiability 在租户全额预付款进入模块账户后增加聚合负债。
func (k Keeper) addEscrowLiability(ctx context.Context, added sdk.Coin) error {
	if err := amount.ValidateNonNegativeUORCoin("escrow liability addition", added); err != nil {
		return types.ErrInternal.Wrap(err.Error())
	}
	current, err := k.escrowLiability(ctx)
	if err != nil {
		return err
	}
	next := sdk.NewCoin(amount.BaseDenom, current.Amount.Add(added.Amount))
	if err := k.EscrowLiabilityUor.Set(ctx, next); err != nil {
		return types.ErrInternal.Wrapf("failed to store escrow liability: %v", err)
	}
	return nil
}

// subtractEscrowLiability 在激活全额付款或 created Lease 全额退款成功后减少聚合负债。
func (k Keeper) subtractEscrowLiability(ctx context.Context, subtracted sdk.Coin) error {
	if err := amount.ValidateNonNegativeUORCoin("escrow liability subtraction", subtracted); err != nil {
		return types.ErrInternal.Wrap(err.Error())
	}
	current, err := k.escrowLiability(ctx)
	if err != nil {
		return err
	}
	if current.Amount.LT(subtracted.Amount) {
		return types.ErrInternal.Wrapf(
			"escrow liability would become negative: current %s, subtraction %s",
			current.Amount,
			subtracted.Amount,
		)
	}
	next := sdk.NewCoin(amount.BaseDenom, current.Amount.Sub(subtracted.Amount))
	if err := k.EscrowLiabilityUor.Set(ctx, next); err != nil {
		return types.ErrInternal.Wrapf("failed to store escrow liability: %v", err)
	}
	return nil
}

// assertEscrowCovered 确认 Resource 模块账户余额能够覆盖所有未结算 Lease。
func (k Keeper) assertEscrowCovered(ctx context.Context) error {
	liability, err := k.escrowLiability(ctx)
	if err != nil {
		return err
	}
	moduleAddress := authtypes.NewModuleAddress(types.ModuleName)
	balance := k.bankKeeper.GetBalance(ctx, moduleAddress, amount.BaseDenom)
	if err := amount.ValidateNonNegativeUORCoin("resource module balance", balance); err != nil {
		return types.ErrInternal.Wrap(err.Error())
	}
	if balance.Amount.LT(liability.Amount) {
		return types.ErrEscrowUnderfunded.Wrapf(
			"resource module balance %s is below escrow liability %s",
			balance.Amount,
			liability.Amount,
		)
	}
	return nil
}
