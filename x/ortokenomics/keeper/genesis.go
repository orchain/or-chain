package keeper

import (
	"context"
	"fmt"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/x/ortokenomics/types"
)

// ValidateGenesis 在纯字段校验之外，使用应用的 origins 地址 codec 校验 Admin。
func (k Keeper) ValidateGenesis(genesis types.GenesisState) error {
	if err := genesis.Validate(); err != nil {
		return err
	}
	admin, err := k.canonicalAccountAddress(genesis.Admin)
	if err != nil {
		return fmt.Errorf("invalid admin: %w", err)
	}
	if admin != genesis.Admin {
		return fmt.Errorf("admin must use canonical address form")
	}
	if genesis.PendingAdmin != "" {
		pending, err := k.canonicalAccountAddress(genesis.PendingAdmin)
		if err != nil {
			return fmt.Errorf("invalid pending admin: %w", err)
		}
		if pending != genesis.PendingAdmin {
			return fmt.Errorf("pending admin must use canonical address form")
		}
	}
	validatorOwnerValidator := msgServer{Keeper: k}
	for _, exit := range genesis.ScheduledExits {
		if _, _, canonicalValidator, err := validatorOwnerValidator.validateValidatorOwner(exit.Owner, exit.ValidatorAddress); err != nil {
			return fmt.Errorf("invalid scheduled exit: %w", err)
		} else if canonicalValidator != exit.ValidatorAddress {
			return fmt.Errorf("scheduled exit validator must use canonical address form")
		}
	}
	return nil
}

// InitGenesis 原子写入参数、管理员、奖励游标和预约退出记录。
func (k Keeper) InitGenesis(ctx context.Context, genesis types.GenesisState) error {
	if err := k.ValidateGenesis(genesis); err != nil {
		return err
	}
	if err := k.syncStakingParams(ctx, genesis.Params); err != nil {
		return err
	}
	state := genesis.RewardState
	if state.CurrentYearStartUnix == 0 {
		blockTime := sdk.UnwrapSDKContext(ctx).BlockTime()
		if !blockTime.IsZero() {
			state.CurrentYearStartUnix = blockTime.Unix()
			state.YearStartSupplyUor = k.bankKeeper.GetSupply(ctx, genesis.Params.MintDenom).Amount.String()
		}
	}
	if err := k.Params.Set(ctx, genesis.Params); err != nil {
		return err
	}
	if err := k.Admin.Set(ctx, genesis.Admin); err != nil {
		return err
	}
	if err := k.PendingAdmin.Set(ctx, genesis.PendingAdmin); err != nil {
		return err
	}
	if err := k.RewardState.Set(ctx, state); err != nil {
		return err
	}
	for _, exit := range genesis.ScheduledExits {
		if err := k.ScheduledExits.Set(ctx, exit.ValidatorAddress, exit); err != nil {
			return err
		}
		if err := k.ScheduledExitQueue.Set(ctx, collections.Join(exit.ExitHeight, exit.ValidatorAddress)); err != nil {
			return err
		}
	}
	return nil
}

// ExportGenesis 导出可被同版本节点重新导入的完整模块状态。
func (k Keeper) ExportGenesis(ctx context.Context) (*types.GenesisState, error) {
	params, err := k.Params.Get(ctx)
	if err != nil {
		return nil, err
	}
	admin, err := k.Admin.Get(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := k.PendingAdmin.Get(ctx)
	if err != nil {
		return nil, err
	}
	state, err := k.RewardState.Get(ctx)
	if err != nil {
		return nil, err
	}
	exits := make([]types.ScheduledExit, 0)
	if err := k.ScheduledExits.Walk(ctx, nil, func(_ string, exit types.ScheduledExit) (bool, error) {
		exits = append(exits, exit)
		return false, nil
	}); err != nil {
		return nil, err
	}
	return &types.GenesisState{Params: params, Admin: admin, PendingAdmin: pending, RewardState: state, ScheduledExits: exits}, nil
}
