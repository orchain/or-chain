package keeper

import (
	"context"
	"errors"
	"math"
	"time"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/x/run/types"
)

// AuthorizationStatus 按共识固定优先级计算授权的动态状态。
// 状态不落库，避免授权到期时依赖定时交易；所有查询和写路径必须复用本函数。
func AuthorizationStatus(authorization types.RunSpendAuthorization, blockTime time.Time) string {
	switch {
	case authorization.RevokedAt > 0:
		return types.AuthorizationStatusRevoked
	case blockTime.Unix() >= authorization.ExpiresAt:
		return types.AuthorizationStatusExpired
	case authorization.SpentUor.Amount.GTE(authorization.SpendLimitUor.Amount):
		return types.AuthorizationStatusExhausted
	default:
		return types.AuthorizationStatusActive
	}
}

// GetAuthorization 按不可复用 ID 读取一个当前或历史授权。
func (k Keeper) GetAuthorization(ctx context.Context, authorizationID uint64) (types.RunSpendAuthorization, error) {
	authorization, err := k.Authorizations.Get(ctx, authorizationID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.RunSpendAuthorization{}, types.ErrAuthorizationNotFound.Wrapf("authorization_id %d", authorizationID)
	}
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	if authorization.AuthorizationId != authorizationID {
		// key/value ID 漂移会让 Run 绑定错误的消费上限，必须按状态损坏拒绝。
		return types.RunSpendAuthorization{}, types.ErrInternal.Wrapf(
			"authorization_id mismatch: key %d value %d",
			authorizationID,
			authorization.AuthorizationId,
		)
	}
	return authorization, nil
}

// GetCurrentAuthorization 读取 owner 当前授权及编号；owner 必须已经由调用方规范化。
func (k Keeper) GetCurrentAuthorization(ctx context.Context, owner string) (types.RunSpendAuthorization, error) {
	authorizationID, err := k.CurrentAuthorizationByOwner.Get(ctx, owner)
	if errors.Is(err, collections.ErrNotFound) {
		return types.RunSpendAuthorization{}, types.ErrAuthorizationNotFound.Wrapf("owner %s has no current authorization", owner)
	}
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	authorization, err := k.GetAuthorization(ctx, authorizationID)
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	if authorization.Owner != owner {
		// owner 指针只能指向同一 owner 的授权；否则可能把另一用户的额度用于本次 Run。
		return types.RunSpendAuthorization{}, types.ErrInternal.Wrapf(
			"current authorization owner mismatch for %s",
			owner,
		)
	}
	return authorization, nil
}

// requireCurrentAuthorization 确认授权仍是 owner 当前指针，供管理和扣费路径统一使用。
func (k Keeper) requireCurrentAuthorization(
	ctx context.Context,
	owner string,
	authorizationID uint64,
) (types.RunSpendAuthorization, error) {
	currentID, err := k.CurrentAuthorizationByOwner.Get(ctx, owner)
	if errors.Is(err, collections.ErrNotFound) {
		return types.RunSpendAuthorization{}, types.ErrAuthorizationNotFound.Wrapf("owner %s has no current authorization", owner)
	}
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	if currentID != authorizationID {
		return types.RunSpendAuthorization{}, types.ErrUnauthorized.Wrapf(
			"authorization_id %d is not current for owner %s",
			authorizationID,
			owner,
		)
	}
	return k.GetAuthorization(ctx, authorizationID)
}

// nextAuthorizationID 以 O(1) 方式分配不可复用授权编号。
func (k Keeper) nextAuthorizationID(ctx context.Context) (uint64, error) {
	id, err := k.NextAuthorizationID.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return 0, types.ErrInternal.Wrap("next_authorization_id is not initialized")
	}
	if err != nil {
		return 0, err
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_authorization_id must be positive")
	}
	if id == math.MaxUint64 {
		return 0, types.ErrOverflow.Wrap("next_authorization_id overflow")
	}
	occupied, err := k.Authorizations.Has(ctx, id)
	if err != nil {
		return 0, err
	}
	if occupied {
		return 0, types.ErrInternal.Wrapf("next_authorization_id %d already exists", id)
	}
	if err := k.NextAuthorizationID.Set(ctx, id+1); err != nil {
		return 0, err
	}
	return id, nil
}

// authorizationRemaining 返回授权剩余额度；持久化校验保证 spent 不大于 limit。
func authorizationRemaining(authorization types.RunSpendAuthorization) (sdk.Coin, error) {
	if err := amount.ValidatePositiveUORCoin("spend_limit_uor", authorization.SpendLimitUor); err != nil {
		return sdk.Coin{}, types.ErrInternal.Wrapf("invalid stored spend_limit_uor: %v", err)
	}
	if err := amount.ValidateNonNegativeUORCoin("spent_uor", authorization.SpentUor); err != nil {
		return sdk.Coin{}, types.ErrInternal.Wrapf("invalid stored spent_uor: %v", err)
	}
	if authorization.SpentUor.Amount.GT(authorization.SpendLimitUor.Amount) {
		return sdk.Coin{}, types.ErrInternal.Wrap("stored spent_uor exceeds spend_limit_uor")
	}
	return sdk.NewCoin(amount.BaseDenom, authorization.SpendLimitUor.Amount.Sub(authorization.SpentUor.Amount)), nil
}

// buildAuthorizationView 组合持久化授权、动态状态、钱包余额和可用额度。
func (k Keeper) buildAuthorizationView(
	ctx context.Context,
	authorization types.RunSpendAuthorization,
	blockTime time.Time,
) (types.RunAuthorizationView, error) {
	remaining, err := authorizationRemaining(authorization)
	if err != nil {
		return types.RunAuthorizationView{}, err
	}
	if err := k.requireBankKeeper(); err != nil {
		return types.RunAuthorizationView{}, err
	}
	ownerBytes, err := k.addressCodec.StringToBytes(authorization.Owner)
	if err != nil {
		return types.RunAuthorizationView{}, types.ErrInternal.Wrapf("invalid stored authorization owner: %v", err)
	}
	wallet := sdk.NewCoin(
		amount.BaseDenom,
		k.bankKeeper.SpendableCoins(ctx, sdk.AccAddress(ownerBytes)).AmountOf(amount.BaseDenom),
	)
	usableAmount := remaining.Amount
	if wallet.Amount.LT(usableAmount) {
		usableAmount = wallet.Amount
	}
	currentID, currentErr := k.CurrentAuthorizationByOwner.Get(ctx, authorization.Owner)
	if currentErr != nil && !errors.Is(currentErr, collections.ErrNotFound) {
		return types.RunAuthorizationView{}, currentErr
	}
	return types.RunAuthorizationView{
		Authorization:      authorization,
		Status:             AuthorizationStatus(authorization, blockTime),
		RemainingUor:       remaining,
		WalletSpendableUor: wallet,
		UsableUor:          sdk.NewCoin(amount.BaseDenom, usableAmount),
		IsCurrent:          currentErr == nil && currentID == authorization.AuthorizationId,
	}, nil
}
