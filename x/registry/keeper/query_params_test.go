package keeper_test

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestParamsQuery(t *testing.T) {
	f := initFixture(t)

	qs := keeper.NewQueryServerImpl(f.keeper)
	params := types.DefaultParams()
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	response, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.NoError(t, err)
	require.Equal(t, &types.QueryParamsResponse{Params: params}, response)
}

func TestParamsQueryUsesDefaultWhenParamsAreMissing(t *testing.T) {
	f := initFixture(t)

	// 缺失 Params 不应把零值参数暴露给前端；零长度限制会误导 Registry 的注册表单和只读客户端。
	require.NoError(t, f.keeper.Params.Remove(f.ctx))

	qs := keeper.NewQueryServerImpl(f.keeper)
	response, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.NoError(t, err)
	require.Equal(t, &types.QueryParamsResponse{Params: types.DefaultParams()}, response)
}

func TestParamsQueryRejectsInvalidStoredParams(t *testing.T) {
	f := initFixture(t)

	// 零长度上限是非法 Registry 配置，查询层应暴露内部状态错误，而不是让客户端按坏配置渲染。
	require.NoError(t, f.keeper.Params.Set(f.ctx, types.Params{}))

	qs := keeper.NewQueryServerImpl(f.keeper)
	_, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Internal, status.Code(err))
}
