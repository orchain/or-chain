package keeper

import (
	"context"
	"fmt"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"

	"orchain/x/ortokenomics/types"
)

// UpdateSlashingParams 由 Admin 更新标准 x/slashing 参数，不分叉处罚状态机。
func (m msgServer) UpdateSlashingParams(ctx context.Context, req *types.MsgUpdateSlashingParams) (*types.MsgUpdateSlashingParamsResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	minimumSigned, err := math.LegacyNewDecFromStr(req.MinSignedPerWindow)
	if err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid min signed per window: %v", err)
	}
	doubleSign, err := math.LegacyNewDecFromStr(req.SlashFractionDoubleSign)
	if err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid double sign slash fraction: %v", err)
	}
	downtime, err := math.LegacyNewDecFromStr(req.SlashFractionDowntime)
	if err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid downtime slash fraction: %v", err)
	}
	if req.DowntimeJailSeconds == 0 || req.DowntimeJailSeconds > maxAdminDurationSeconds {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("downtime jail seconds is invalid")
	}
	params := slashingtypes.NewParams(
		req.SignedBlocksWindow,
		minimumSigned,
		time.Duration(req.DowntimeJailSeconds)*time.Second,
		doubleSign,
		downtime,
	)
	if err := params.Validate(); err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid slashing params: %v", err)
	}
	if err := m.slashingKeeper.SetParams(ctx, params); err != nil {
		return nil, fmt.Errorf("store slashing params: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_slashing_params_updated",
		sdk.NewAttribute("admin", req.Authority),
		sdk.NewAttribute("signed_blocks_window", fmt.Sprint(req.SignedBlocksWindow)),
	)
	return &types.MsgUpdateSlashingParamsResponse{}, nil
}

// ScheduleUpgrade 由 Admin 写入标准 x/upgrade 计划；节点软件仍需 Validator 自行安装。
func (m msgServer) ScheduleUpgrade(ctx context.Context, req *types.MsgScheduleUpgrade) (*types.MsgScheduleUpgradeResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	plan := upgradetypes.Plan{Name: req.Name, Height: req.Height, Info: req.Info}
	if err := plan.ValidateBasic(); err != nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf("invalid upgrade plan: %v", err)
	}
	if plan.Height <= sdk.UnwrapSDKContext(ctx).BlockHeight() {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("upgrade height must be in the future")
	}
	if err := m.upgradeKeeper.ScheduleUpgrade(ctx, plan); err != nil {
		return nil, fmt.Errorf("schedule software upgrade: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_upgrade_scheduled",
		sdk.NewAttribute("admin", req.Authority),
		sdk.NewAttribute("name", plan.Name),
		sdk.NewAttribute("height", fmt.Sprint(plan.Height)),
	)
	return &types.MsgScheduleUpgradeResponse{}, nil
}

// CancelUpgrade 由 Admin 清除尚未执行的标准升级计划。
func (m msgServer) CancelUpgrade(ctx context.Context, req *types.MsgCancelUpgrade) (*types.MsgCancelUpgradeResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if err := m.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}
	if err := m.upgradeKeeper.ClearUpgradePlan(ctx); err != nil {
		return nil, fmt.Errorf("cancel software upgrade: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_upgrade_cancelled", sdk.NewAttribute("admin", req.Authority))
	return &types.MsgCancelUpgradeResponse{}, nil
}

const maxAdminDurationSeconds uint64 = 9_223_372_036
