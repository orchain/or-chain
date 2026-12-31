package keeper

import (
	"context"
	"fmt"

	"orchain/x/ortokenomics/types"
)

type queryServer struct{ Keeper }

// NewQueryServerImpl 返回经济参数与发行状态的只读 gRPC 服务。
func NewQueryServerImpl(k Keeper) types.QueryServer { return &queryServer{Keeper: k} }

func (q queryServer) Params(ctx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	params, err := q.Keeper.Params.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read tokenomics params: %w", err)
	}
	return &types.QueryParamsResponse{Params: params}, nil
}

func (q queryServer) RewardState(ctx context.Context, _ *types.QueryRewardStateRequest) (*types.QueryRewardStateResponse, error) {
	state, err := q.Keeper.RewardState.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read reward state: %w", err)
	}
	return &types.QueryRewardStateResponse{RewardState: state}, nil
}

func (q queryServer) Admin(ctx context.Context, _ *types.QueryAdminRequest) (*types.QueryAdminResponse, error) {
	admin, err := q.Keeper.Admin.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read admin: %w", err)
	}
	pending, err := q.Keeper.PendingAdmin.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("read pending admin: %w", err)
	}
	return &types.QueryAdminResponse{Admin: admin, PendingAdmin: pending}, nil
}

func (q queryServer) ScheduledExit(ctx context.Context, req *types.QueryScheduledExitRequest) (*types.QueryScheduledExitResponse, error) {
	if req == nil || req.ValidatorAddress == "" {
		return nil, fmt.Errorf("validator_address cannot be empty")
	}
	exit, err := q.Keeper.ScheduledExits.Get(ctx, req.ValidatorAddress)
	if err != nil {
		return nil, fmt.Errorf("read scheduled exit: %w", err)
	}
	return &types.QueryScheduledExitResponse{ScheduledExit: exit}, nil
}

var _ types.QueryServer = (*queryServer)(nil)
