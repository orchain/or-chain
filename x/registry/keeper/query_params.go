package keeper

import (
	"context"
	"errors"

	"cosmossdk.io/collections"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"orchain/x/registry/types"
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
		// 只读参数查询遇到缺失状态时回退默认参数，避免 Registry 表单拿到全零长度限制后误判业务规则。
		params = types.DefaultParams()
	}
	if err := params.Validate(); err != nil {
		// 非法 Registry Params 代表链状态损坏或迁移错误，不能作为正常配置返回给注册表客户端。
		return nil, status.Error(codes.Internal, "invalid stored params")
	}

	return &types.QueryParamsResponse{Params: params}, nil
}
