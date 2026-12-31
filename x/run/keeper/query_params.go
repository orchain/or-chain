package keeper

import (
	"context"
	"errors"

	"cosmossdk.io/collections"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"orchain/x/run/types"
)

func (q queryServer) Params(ctx context.Context, req *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	params, err := q.k.Params.Get(ctx)
	if err != nil {
		if !errors.Is(err, collections.ErrNotFound) {
			return nil, status.Error(codes.Internal, "internal error")
		}
		// Run 的超时和默认执行器影响状态机语义；缺失 Params 时查询默认值，避免返回不可用的零值配置。
		params = types.DefaultParams()
	}
	if err := params.Validate(); err != nil {
		// 非法 Run Params 会破坏执行状态机，查询层应返回内部错误而不是暴露坏配置。
		return nil, status.Error(codes.Internal, "invalid stored params")
	}

	return &types.QueryParamsResponse{Params: params}, nil
}
