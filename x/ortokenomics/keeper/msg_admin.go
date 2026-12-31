package keeper

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"

	"orchain/x/ortokenomics/types"
)

// UpdateParams 由当前 Admin 更新未来经济参数，并同步标准 x/staking 的对应参数。
func (m msgServer) UpdateParams(ctx context.Context, req *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	if err := req.Params.Validate(); err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid tokenomics params: %v", err)
	}

	if err := m.syncStakingParams(ctx, req.Params); err != nil {
		return nil, err
	}

	state, err := m.RewardState.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read reward state: %w", err)
	}
	state.ParameterVersion++
	// 参数切换块不混用旧公式的时间和余数，下一块仅建立新参数游标。
	state.LastRewardTimeUnixNano = 0
	state.Remainder = "0"
	if err := m.Params.Set(ctx, req.Params); err != nil {
		return nil, fmt.Errorf("store tokenomics params: %w", err)
	}
	if err := m.RewardState.Set(ctx, state); err != nil {
		return nil, fmt.Errorf("store reward state: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_params_updated",
		sdk.NewAttribute("admin", req.Authority),
		sdk.NewAttribute("parameter_version", fmt.Sprint(state.ParameterVersion)),
		sdk.NewAttribute("max_validators", fmt.Sprint(req.Params.MaxValidators)),
	)
	return &types.MsgUpdateParamsResponse{}, nil
}

// syncStakingParams 保证自定义参数与标准 x/staking 的实际共识参数只有一个结果。
func (k Keeper) syncStakingParams(ctx context.Context, params types.Params) error {
	stakingParams, err := k.stakingKeeper.GetParams(ctx)
	if err != nil {
		return fmt.Errorf("read staking params: %w", err)
	}
	commissionMin, _ := math.LegacyNewDecFromStr(params.CommissionMin)
	stakingParams.MaxValidators = params.MaxValidators
	stakingParams.UnbondingTime = time.Duration(params.UnbondingSeconds) * time.Second
	stakingParams.MinCommissionRate = commissionMin
	if err := k.stakingKeeper.SetParams(ctx, stakingParams); err != nil {
		return fmt.Errorf("synchronize staking params: %w", err)
	}
	return nil
}

// SetRewardPaused 紧急停止或恢复新增发行；已发奖励与用户本金不受影响。
func (m msgServer) SetRewardPaused(ctx context.Context, req *types.MsgSetRewardPaused) (*types.MsgSetRewardPausedResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	params, err := m.Params.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read tokenomics params: %w", err)
	}
	params.Paused = req.Paused
	state, err := m.RewardState.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read reward state: %w", err)
	}
	state.LastRewardTimeUnixNano = 0
	state.Remainder = "0"
	if err := m.Params.Set(ctx, params); err != nil {
		return nil, fmt.Errorf("store tokenomics params: %w", err)
	}
	if err := m.RewardState.Set(ctx, state); err != nil {
		return nil, fmt.Errorf("store reward state: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_reward_pause_changed",
		sdk.NewAttribute("admin", req.Authority),
		sdk.NewAttribute("paused", fmt.Sprint(req.Paused)),
	)
	return &types.MsgSetRewardPausedResponse{}, nil
}

// ProposeAdmin 由当前 Admin 提名新地址；提名不会立即转移权限。
func (m msgServer) ProposeAdmin(ctx context.Context, req *types.MsgProposeAdmin) (*types.MsgProposeAdminResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	pending, err := m.canonicalAccountAddress(req.PendingAdmin)
	if err != nil {
		return nil, sdkerrors.ErrInvalidAddress.Wrapf("invalid pending admin: %v", err)
	}
	admin, err := m.Admin.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read admin: %w", err)
	}
	if pending == admin {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("pending admin must differ from current admin")
	}
	if err := m.PendingAdmin.Set(ctx, pending); err != nil {
		return nil, fmt.Errorf("store pending admin: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_admin_proposed",
		sdk.NewAttribute("admin", req.Authority),
		sdk.NewAttribute("pending_admin", pending),
	)
	return &types.MsgProposeAdminResponse{}, nil
}

// AcceptAdmin 只有被提名地址本人签名后才完成权限转移。
func (m msgServer) AcceptAdmin(ctx context.Context, req *types.MsgAcceptAdmin) (*types.MsgAcceptAdminResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	candidate, err := m.canonicalAccountAddress(req.PendingAdmin)
	if err != nil {
		return nil, sdkerrors.ErrInvalidAddress.Wrapf("invalid pending admin: %v", err)
	}
	pending, err := m.PendingAdmin.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read pending admin: %w", err)
	}
	if candidate != pending || pending == "" {
		return nil, sdkerrors.ErrUnauthorized.Wrap("signer is not the pending admin")
	}
	if err := m.Admin.Set(ctx, candidate); err != nil {
		return nil, fmt.Errorf("store admin: %w", err)
	}
	if err := m.PendingAdmin.Set(ctx, ""); err != nil {
		return nil, fmt.Errorf("clear pending admin: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_admin_accepted", sdk.NewAttribute("admin", candidate))
	return &types.MsgAcceptAdminResponse{}, nil
}

// RequireAdmin 是跨模块共享的动态权限边界；每次从当前交易上下文读取 Admin，
// 提名不会生效，只有 AcceptAdmin 落库后新钱包才获得权限；读取失败直接返回错误。
func (k Keeper) RequireAdmin(ctx context.Context, signer string) error {
	canonicalSigner, err := k.canonicalAccountAddress(signer)
	if err != nil {
		return sdkerrors.ErrInvalidAddress.Wrapf("invalid admin signer: %v", err)
	}
	admin, err := k.Admin.Get(ctx)
	if err != nil {
		return fmt.Errorf("read admin: %w", err)
	}
	if canonicalSigner != admin {
		return sdkerrors.ErrUnauthorized.Wrap("signer is not the current admin")
	}
	return nil
}

// canonicalAccountAddress 同时拒绝错误前缀、非20字节和不可签名的全零管理员地址。
func (k Keeper) canonicalAccountAddress(value string) (string, error) {
	addressBytes, err := k.addressCodec.StringToBytes(value)
	if err != nil {
		return "", err
	}
	if len(addressBytes) != 20 {
		return "", fmt.Errorf("address must contain 20 bytes")
	}
	if bytes.Equal(addressBytes, make([]byte, 20)) {
		return "", fmt.Errorf("address must not be zero")
	}
	return k.addressCodec.BytesToString(addressBytes)
}
