package keeper

import (
	"context"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"orchain/x/run/types"
)

// RunAuthorizationByOwner 查询 owner 当前授权的动态视图。
func (q queryServer) RunAuthorizationByOwner(
	ctx context.Context,
	req *types.QueryRunAuthorizationByOwnerRequest,
) (*types.QueryRunAuthorizationByOwnerResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	owner, err := canonicalAddress(q.k.addressCodec, "owner", req.Owner)
	if err != nil {
		return nil, err
	}
	authorization, err := q.k.GetCurrentAuthorization(ctx, owner)
	if err != nil {
		if types.ErrAuthorizationNotFound.Is(err) {
			// 查询一个从未授权的钱包属于正常资源空态；返回标准 gRPC NotFound，
			// 让 Gateway 生成 HTTP 404，前端才能显示“未授权”，同时保留其他存储错误的原始失败分类。
			return nil, status.Error(codes.NotFound, err.Error())
		}
		return nil, err
	}
	view, err := q.k.buildAuthorizationView(ctx, authorization, sdk.UnwrapSDKContext(ctx).BlockTime())
	if err != nil {
		return nil, err
	}
	return &types.QueryRunAuthorizationByOwnerResponse{AuthorizationView: view}, nil
}

// RunAuthorizationCharges 按授权二级索引稳定分页，并从唯一主流水读取金额。
func (q queryServer) RunAuthorizationCharges(
	ctx context.Context,
	req *types.QueryRunAuthorizationChargesRequest,
) (*types.QueryRunAuthorizationChargesResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if req.AuthorizationId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("authorization_id must be positive")
	}
	if _, err := q.k.GetAuthorization(ctx, req.AuthorizationId); err != nil {
		return nil, err
	}
	charges, pageResponse, err := query.CollectionPaginate(
		ctx,
		q.k.AuthorizationChargeIndex,
		req.Pagination,
		func(
			indexKey collections.Pair[uint64, collections.Pair[uint64, uint64]],
			_ collections.NoValue,
		) (types.RunUsageCharge, error) {
			runSequence := indexKey.K2()
			charge, err := q.k.RunUsageCharges.Get(ctx, runSequence)
			if err != nil {
				// 二级索引存在但主流水缺失会破坏授权 spent 审计，不能静默跳过。
				return types.RunUsageCharge{}, types.ErrInternal.Wrapf(
					"authorization charge index references missing run_id %d sequence %d: %v",
					runSequence.K1(),
					runSequence.K2(),
					err,
				)
			}
			if charge.AuthorizationId != req.AuthorizationId {
				return types.RunUsageCharge{}, types.ErrInternal.Wrap("authorization charge index points to another authorization")
			}
			return charge, nil
		},
		query.WithCollectionPaginationPairPrefix[uint64, collections.Pair[uint64, uint64]](req.AuthorizationId),
	)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunAuthorizationChargesResponse{Charges: charges, Pagination: pageResponse}, nil
}

// RunCharges 按 (run_id, usage_sequence) 主键前缀稳定分页。
func (q queryServer) RunCharges(
	ctx context.Context,
	req *types.QueryRunChargesRequest,
) (*types.QueryRunChargesResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if req.RunId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("run_id must be positive")
	}
	if _, err := q.k.GetRun(ctx, req.RunId); err != nil {
		return nil, err
	}
	charges, pageResponse, err := query.CollectionPaginate(
		ctx,
		q.k.RunUsageCharges,
		req.Pagination,
		func(key collections.Pair[uint64, uint64], charge types.RunUsageCharge) (types.RunUsageCharge, error) {
			if charge.RunId != key.K1() || charge.UsageSequence != key.K2() {
				return types.RunUsageCharge{}, types.ErrInternal.Wrapf(
					"run usage charge key mismatch for run_id %d sequence %d",
					key.K1(),
					key.K2(),
				)
			}
			return charge, nil
		},
		query.WithCollectionPaginationPairPrefix[uint64, uint64](req.RunId),
	)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunChargesResponse{Charges: charges, Pagination: pageResponse}, nil
}

// RunCharge 按 (run_id, usage_sequence) 精确查询单笔流水，供幂等恢复核对 hash 与累计 token。
func (q queryServer) RunCharge(
	ctx context.Context,
	req *types.QueryRunChargeRequest,
) (*types.QueryRunChargeResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if req.RunId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("run_id must be positive")
	}
	charge, err := q.k.RunUsageCharges.Get(ctx, collections.Join(req.RunId, req.UsageSequence))
	if err != nil {
		return nil, types.ErrRunUsageChargeNotFound.Wrapf(
			"run_id %d usage_sequence %d: %v",
			req.RunId,
			req.UsageSequence,
			err,
		)
	}
	if charge.RunId != req.RunId || charge.UsageSequence != req.UsageSequence {
		return nil, types.ErrInternal.Wrap("run usage charge key does not match stored record")
	}
	return &types.QueryRunChargeResponse{Charge: charge}, nil
}

// RunAuthorizationByID 查询当前或历史授权的动态视图。
func (q queryServer) RunAuthorizationByID(
	ctx context.Context,
	req *types.QueryRunAuthorizationByIDRequest,
) (*types.QueryRunAuthorizationByIDResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	if req.AuthorizationId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("authorization_id must be positive")
	}
	authorization, err := q.k.GetAuthorization(ctx, req.AuthorizationId)
	if err != nil {
		return nil, err
	}
	view, err := q.k.buildAuthorizationView(ctx, authorization, sdk.UnwrapSDKContext(ctx).BlockTime())
	if err != nil {
		return nil, err
	}
	return &types.QueryRunAuthorizationByIDResponse{AuthorizationView: view}, nil
}

// RunAuthorizations 分页返回全部授权的动态视图，专供固定高度索引器重建完整派生状态。
func (q queryServer) RunAuthorizations(
	ctx context.Context,
	req *types.QueryRunAuthorizationsRequest,
) (*types.QueryRunAuthorizationsResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	views, pageResponse, err := query.CollectionPaginate(
		ctx,
		q.k.Authorizations,
		req.Pagination,
		func(key uint64, authorization types.RunSpendAuthorization) (types.RunAuthorizationView, error) {
			if key == 0 || authorization.AuthorizationId != key {
				return types.RunAuthorizationView{}, types.ErrInternal.Wrapf("authorization key mismatch for authorization_id %d", key)
			}
			return q.k.buildAuthorizationView(ctx, authorization, now)
		},
	)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunAuthorizationsResponse{AuthorizationViews: views, Pagination: pageResponse}, nil
}

// RunUsageCharges 分页返回全部消费流水，供索引器与 Run/Authorization 在同一高度发布。
func (q queryServer) RunUsageCharges(
	ctx context.Context,
	req *types.QueryRunUsageChargesRequest,
) (*types.QueryRunUsageChargesResponse, error) {
	if req == nil {
		return nil, types.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	charges, pageResponse, err := query.CollectionPaginate(
		ctx,
		q.k.RunUsageCharges,
		req.Pagination,
		func(key collections.Pair[uint64, uint64], charge types.RunUsageCharge) (types.RunUsageCharge, error) {
			if charge.RunId != key.K1() || charge.UsageSequence != key.K2() {
				return types.RunUsageCharge{}, types.ErrInternal.Wrapf(
					"run usage charge key mismatch for run_id %d sequence %d",
					key.K1(),
					key.K2(),
				)
			}
			return charge, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return &types.QueryRunUsageChargesResponse{Charges: charges, Pagination: pageResponse}, nil
}
