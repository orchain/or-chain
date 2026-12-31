package keeper_test

import (
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/stretchr/testify/require"

	"orchain/x/run/keeper"
	"orchain/x/run/types"
)

func TestParamsQuery(t *testing.T) {
	f := initFixture(t)

	qs := keeper.NewQueryServerImpl(f.keeper)
	params := testRunParams(t)
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	response, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.NoError(t, err)
	require.Equal(t, &types.QueryParamsResponse{Params: params}, response)
}

func TestParamsQueryFailsClosedWhenParamsAreMissing(t *testing.T) {
	f := initFixture(t)

	// 源码默认模板不再包含 Operator；链状态缺失时不能猜测部署身份，查询必须暴露内部错误。
	require.NoError(t, f.keeper.Params.Remove(f.ctx))

	qs := keeper.NewQueryServerImpl(f.keeper)
	_, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Internal, status.Code(err))
}

func TestParamsQueryRejectsInvalidStoredParams(t *testing.T) {
	f := initFixture(t)

	// 零超时和空默认执行器会破坏 Run 状态机语义，查询层必须把坏状态暴露为内部错误。
	require.NoError(t, f.keeper.Params.Set(f.ctx, types.Params{}))

	qs := keeper.NewQueryServerImpl(f.keeper)
	_, err := qs.Params(f.ctx, &types.QueryParamsRequest{})
	require.Error(t, err)
	require.Equal(t, codes.Internal, status.Code(err))
}
