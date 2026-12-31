package keeper_test

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/stretchr/testify/require"

	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
)

func TestParamsQuery(t *testing.T) {
	f := initFixture(t)

	qs := keeper.NewQueryServerImpl(f.keeper)
	params := testResourceParams(t)
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	response, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.NoError(t, err)
	require.Equal(t, &types.QueryParamsResponse{Params: params}, response)
}

func TestParamsQueryFailsClosedWhenParamsAreMissing(t *testing.T) {
	f := initFixture(t)

	// Params 丢失时不存在可信的部署 Operator；查询不能回退到源码身份或返回空地址。
	require.NoError(t, f.keeper.Params.Remove(f.ctx))

	qs := keeper.NewQueryServerImpl(f.keeper)
	_, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Internal, status.Code(err))
}

func TestParamsQueryRejectsInvalidStoredParams(t *testing.T) {
	f := initFixture(t)

	// 空默认资源 operator 是非法链配置，查询层不能把它当成可用参数返回给调度端。
	require.NoError(t, f.keeper.Params.Set(f.ctx, types.Params{}))

	qs := keeper.NewQueryServerImpl(f.keeper)
	_, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Internal, status.Code(err))
}
