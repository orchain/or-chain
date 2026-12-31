package keeper

import (
	"context"

	"orchain/x/run/types"
)

func (q queryServer) Run(ctx context.Context, req *types.QueryRunRequest) (*types.QueryRunResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// RunId 是从 1 递增的链上主键，0 只能表示调用方入参错误，先返回 invalid request 便于 API 客户端正确处理。
	if req.RunId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("run_id must be positive")
	}

	run, err := q.k.GetRun(ctx, req.RunId)
	if err != nil {
		return nil, err
	}
	params, err := q.k.loadParamsForRead(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRunForRead(q.k.addressCodec, params, run); err != nil {
		return nil, err
	}
	run, err = canonicalizeStoredRunActors(q.k.addressCodec, run)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunResponse{Run: run}, nil
}

func (q queryServer) RunsByCreator(ctx context.Context, req *types.QueryRunsByCreatorRequest) (*types.QueryRunsByCreatorResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	creator, err := canonicalAddress(q.k.addressCodec, "creator", req.Creator)
	if err != nil {
		return nil, err
	}

	// creator 过滤用于用户个人历史；当前没有二级索引，过滤逻辑集中在 paginateRuns。
	runs, pageRes, err := q.k.paginateRuns(ctx, req.Pagination, func(run types.Run) (bool, error) {
		return storedAddressEquals(q.k.addressCodec, "run creator", run.Creator, creator)
	}, false)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunsByCreatorResponse{Runs: runs, Pagination: pageRes}, nil
}

func (q queryServer) RunsByTarget(ctx context.Context, req *types.QueryRunsByTargetRequest) (*types.QueryRunsByTargetResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if !types.IsValidRunType(req.RunType) {
		return nil, types.ErrInvalidRequest.Wrap("run_type is invalid")
	}
	if req.TargetId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("target_id must be positive")
	}

	runs, pageRes, err := q.k.paginateRuns(ctx, req.Pagination, func(run types.Run) (bool, error) {
		return run.RunType == req.RunType && run.TargetId == req.TargetId, nil
	}, false)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunsByTargetResponse{Runs: runs, Pagination: pageRes}, nil
}

func (q queryServer) RecentRuns(ctx context.Context, req *types.QueryRecentRunsRequest) (*types.QueryRecentRunsResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}

	// recent 查询通过反向分页读取主键较新的记录，用于首页或监控面板。
	runs, pageRes, err := q.k.paginateRuns(ctx, req.Pagination, nil, true)
	if err != nil {
		return nil, err
	}
	return &types.QueryRecentRunsResponse{Runs: runs, Pagination: pageRes}, nil
}

func (q queryServer) RunsByOperator(ctx context.Context, req *types.QueryRunsByOperatorRequest) (*types.QueryRunsByOperatorResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	operator, err := canonicalAddress(q.k.addressCodec, "operator", req.Operator)
	if err != nil {
		return nil, err
	}

	runs, pageRes, err := q.k.paginateRuns(ctx, req.Pagination, func(run types.Run) (bool, error) {
		if run.Operator == "" {
			return false, nil
		}
		return storedAddressEquals(q.k.addressCodec, "run operator", run.Operator, operator)
	}, true)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunsByOperatorResponse{Runs: runs, Pagination: pageRes}, nil
}
