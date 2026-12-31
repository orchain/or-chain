package keeper

import (
	"context"
	"errors"
	"strconv"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/x/run/types"
)

// CreateRunAuthorization 创建一条全新授权生命周期，并更新 owner 当前指针。
func (m msgServer) CreateRunAuthorization(
	ctx context.Context,
	msg *types.MsgCreateRunAuthorization,
) (*types.MsgCreateRunAuthorizationResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	owner, err := canonicalAddress(m.addressCodec, "owner", msg.Owner)
	if err != nil {
		return nil, err
	}
	if err := amount.ValidatePositiveUORCoin("spend_limit_uor", msg.SpendLimitUor); err != nil {
		return nil, types.ErrInvalidAmount.Wrap(err.Error())
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	if msg.ExpiresAt <= now.Unix() {
		return nil, types.ErrInvalidRequest.Wrap("expires_at must be later than current block time")
	}

	currentID, currentErr := m.CurrentAuthorizationByOwner.Get(ctx, owner)
	if currentErr != nil && !errors.Is(currentErr, collections.ErrNotFound) {
		return nil, currentErr
	}
	if currentErr == nil {
		current, err := m.GetAuthorization(ctx, currentID)
		if err != nil {
			return nil, err
		}
		status := AuthorizationStatus(current, now)
		if status == types.AuthorizationStatusActive || status == types.AuthorizationStatusExhausted {
			// exhausted 授权仍可通过 Update 增额恢复，不能借 Create 绕过历史累计值。
			return nil, types.ErrAuthorizationConflict.Wrapf(
				"owner %s already has %s authorization_id %d",
				owner,
				status,
				currentID,
			)
		}
	}

	authorizationID, err := m.nextAuthorizationID(ctx)
	if err != nil {
		return nil, err
	}
	authorization := types.RunSpendAuthorization{
		AuthorizationId:          authorizationID,
		Owner:                    owner,
		SpendLimitUor:            msg.SpendLimitUor,
		SpentUor:                 amount.ZeroUORCoin(),
		CreatedAt:                now.Unix(),
		UpdatedAt:                now.Unix(),
		ExpiresAt:                msg.ExpiresAt,
		AllowPlatformRunCreation: msg.AllowPlatformRunCreation,
	}
	if err := m.Authorizations.Set(ctx, authorizationID, authorization); err != nil {
		return nil, err
	}
	if err := m.CurrentAuthorizationByOwner.Set(ctx, owner, authorizationID); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeRunAuthorizationCreated,
			sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(authorizationID, 10)),
			sdk.NewAttribute(types.AttributeKeyCreator, owner),
			sdk.NewAttribute(types.AttributeKeySpendLimitUOR, authorization.SpendLimitUor.Amount.String()),
			sdk.NewAttribute(types.AttributeKeyExpiresAt, strconv.FormatInt(msg.ExpiresAt, 10)),
		),
	)
	return &types.MsgCreateRunAuthorizationResponse{AuthorizationId: authorizationID}, nil
}

// UpdateRunAuthorization 修改当前授权上限和有效期，保留 ID 与累计消费。
func (m msgServer) UpdateRunAuthorization(
	ctx context.Context,
	msg *types.MsgUpdateRunAuthorization,
) (*types.MsgUpdateRunAuthorizationResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	owner, err := canonicalAddress(m.addressCodec, "owner", msg.Owner)
	if err != nil {
		return nil, err
	}
	if msg.AuthorizationId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("authorization_id must be positive")
	}
	if err := amount.ValidatePositiveUORCoin("spend_limit_uor", msg.SpendLimitUor); err != nil {
		return nil, types.ErrInvalidAmount.Wrap(err.Error())
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	if msg.ExpiresAt <= now.Unix() {
		return nil, types.ErrInvalidRequest.Wrap("expires_at must be later than current block time")
	}
	authorization, err := m.requireCurrentAuthorization(ctx, owner, msg.AuthorizationId)
	if err != nil {
		return nil, err
	}
	if authorization.Owner != owner {
		return nil, types.ErrUnauthorized.Wrap("authorization owner does not match signer")
	}
	status := AuthorizationStatus(authorization, now)
	if status == types.AuthorizationStatusExpired || status == types.AuthorizationStatusRevoked {
		return nil, types.ErrAuthorizationInactive.Wrapf("cannot update %s authorization", status)
	}
	if msg.SpendLimitUor.Amount.LT(authorization.SpentUor.Amount) {
		return nil, types.ErrInvalidAmount.Wrap("spend_limit_uor cannot be lower than spent_uor")
	}
	authorization.SpendLimitUor = msg.SpendLimitUor
	authorization.ExpiresAt = msg.ExpiresAt
	authorization.UpdatedAt = now.Unix()
	if err := m.Authorizations.Set(ctx, authorization.AuthorizationId, authorization); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeRunAuthorizationUpdated,
			sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(authorization.AuthorizationId, 10)),
			sdk.NewAttribute(types.AttributeKeyCreator, owner),
			sdk.NewAttribute(types.AttributeKeySpendLimitUOR, authorization.SpendLimitUor.Amount.String()),
			sdk.NewAttribute(types.AttributeKeySpentUOR, authorization.SpentUor.Amount.String()),
			sdk.NewAttribute(types.AttributeKeyExpiresAt, strconv.FormatInt(authorization.ExpiresAt, 10)),
		),
	)
	return &types.MsgUpdateRunAuthorizationResponse{}, nil
}

// SetPlatformRunCreation 只修改当前授权的代建开关；额度、累计消费和有效期保持原值。
func (m msgServer) SetPlatformRunCreation(
	ctx context.Context,
	msg *types.MsgSetPlatformRunCreation,
) (*types.MsgSetPlatformRunCreationResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	owner, err := canonicalAddress(m.addressCodec, "owner", msg.Owner)
	if err != nil {
		return nil, err
	}
	if msg.AuthorizationId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("authorization_id must be positive")
	}
	authorization, err := m.requireCurrentAuthorization(ctx, owner, msg.AuthorizationId)
	if err != nil {
		return nil, err
	}
	if authorization.Owner != owner {
		return nil, types.ErrUnauthorized.Wrap("authorization owner does not match signer")
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	status := AuthorizationStatus(authorization, now)
	if status == types.AuthorizationStatusExpired || status == types.AuthorizationStatusRevoked {
		return nil, types.ErrAuthorizationInactive.Wrapf("cannot update %s authorization", status)
	}
	authorization.AllowPlatformRunCreation = msg.Allowed
	authorization.UpdatedAt = now.Unix()
	if err := m.Authorizations.Set(ctx, authorization.AuthorizationId, authorization); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypePlatformRunCreationUpdated,
			sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(authorization.AuthorizationId, 10)),
			sdk.NewAttribute(types.AttributeKeyCreator, owner),
			sdk.NewAttribute(types.AttributeKeyPlatformRunCreationAllowed, strconv.FormatBool(msg.Allowed)),
		),
	)
	return &types.MsgSetPlatformRunCreationResponse{}, nil
}

// RevokeRunAuthorization 永久撤销当前授权；撤销不触发任何 Bank 调用。
func (m msgServer) RevokeRunAuthorization(
	ctx context.Context,
	msg *types.MsgRevokeRunAuthorization,
) (*types.MsgRevokeRunAuthorizationResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	owner, err := canonicalAddress(m.addressCodec, "owner", msg.Owner)
	if err != nil {
		return nil, err
	}
	if msg.AuthorizationId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("authorization_id must be positive")
	}
	authorization, err := m.requireCurrentAuthorization(ctx, owner, msg.AuthorizationId)
	if err != nil {
		return nil, err
	}
	if authorization.Owner != owner {
		return nil, types.ErrUnauthorized.Wrap("authorization owner does not match signer")
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	status := AuthorizationStatus(authorization, now)
	if status == types.AuthorizationStatusExpired {
		return nil, types.ErrAuthorizationInactive.Wrap("cannot revoke expired authorization")
	}
	if status == types.AuthorizationStatusRevoked {
		return nil, types.ErrAuthorizationInactive.Wrap("authorization is already revoked")
	}
	authorization.RevokedAt = now.Unix()
	authorization.UpdatedAt = now.Unix()
	if err := m.Authorizations.Set(ctx, authorization.AuthorizationId, authorization); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeRunAuthorizationRevoked,
			sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(authorization.AuthorizationId, 10)),
			sdk.NewAttribute(types.AttributeKeyCreator, owner),
			sdk.NewAttribute(types.AttributeKeySpentUOR, authorization.SpentUor.Amount.String()),
		),
	)
	return &types.MsgRevokeRunAuthorizationResponse{}, nil
}
