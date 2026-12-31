package keeper

import (
	"context"
	"errors"

	"cosmossdk.io/collections"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"orchain/x/resource/types"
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
		// Resource 的默认执行器属于固定链配置；缺失 Params 时查询默认值，不能向客户端暴露空 operator。
		params = types.DefaultParams()
	}
	if err := params.Validate(); err != nil {
		// 非法 Resource Params 会影响租赁调度语义，查询层必须把它视为内部状态错误。
		return nil, status.Error(codes.Internal, "invalid stored params")
	}

	return &types.QueryParamsResponse{Params: params}, nil
}
