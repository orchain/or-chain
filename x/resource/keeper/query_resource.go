package keeper

import (
	"context"

	"orchain/x/resource/types"
)

func (q queryServer) Resource(ctx context.Context, req *types.QueryResourceRequest) (*types.QueryResourceResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// ResourceId 由模块自增分配且从 1 开始，0 是非法查询参数，不能伪装成链上资源不存在。
	if req.ResourceId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("resource_id must be positive")
	}

	resource, err := q.k.GetResourceListing(ctx, req.ResourceId)
	if err != nil {
		return nil, err
	}
	params, err := q.k.loadParamsForRead(ctx)
	if err != nil {
		return nil, err
	}
	if err := q.k.validateStoredResourceInventoryForRead(ctx, params, resource); err != nil {
		return nil, err
	}
	// 查询输出沿用当前 Msg 写路径的规范文本，兼容旧 Genesis 中合法但带首尾空白的展示字段。
	resource = normalizeResourceText(resource)
	return &types.QueryResourceResponse{Resource: resource}, nil
}

func (q queryServer) Resources(ctx context.Context, req *types.QueryResourcesRequest) (*types.QueryResourcesResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}

	// 筛选请求整体交给 Keeper，使谓词能在分页计数前读取资源状态和规范化 owner 地址。
	resources, pageRes, err := q.k.paginateResources(ctx, req)
	if err != nil {
		return nil, err
	}
	return &types.QueryResourcesResponse{Resources: resources, Pagination: pageRes}, nil
}

func (q queryServer) Lease(ctx context.Context, req *types.QueryLeaseRequest) (*types.QueryLeaseResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	// LeaseId 由模块自增分配且从 1 开始，0 表示客户端没有传入有效租赁编号，应返回 invalid request。
	if req.LeaseId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("lease_id must be positive")
	}

	lease, err := q.k.GetLeaseRecord(ctx, req.LeaseId)
	if err != nil {
		return nil, err
	}
	params, err := q.k.loadParamsForRead(ctx)
	if err != nil {
		return nil, err
	}
	if err := q.k.validateStoredLeaseForRead(ctx, params, lease); err != nil {
		return nil, err
	}
	return &types.QueryLeaseResponse{Lease: lease}, nil
}

func (q queryServer) Leases(ctx context.Context, req *types.QueryLeasesRequest) (*types.QueryLeasesResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}

	// 租赁 owner 来自关联资源，必须在 Keeper 的筛选遍历中解析，不能让前端对已分页结果二次过滤。
	leases, pageRes, err := q.k.paginateLeases(ctx, req)
	if err != nil {
		return nil, err
	}
	return &types.QueryLeasesResponse{Leases: leases, Pagination: pageRes}, nil
}
