package keeper_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/run/keeper"
	"orchain/x/run/types"
)

func TestMsgUpdateParams(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	params := testRunParams(t)
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	authorityStr, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)

	// 使用默认参数
	testCases := []struct {
		name      string
		input     *types.MsgUpdateParams
		expErr    bool
		expErrMsg string
	}{
		{
			name: "nil message",
			// Run 参数控制 operator 与超时等关键规则，nil 更新请求应返回错误而不是 panic。
			input:     nil,
			expErr:    true,
			expErrMsg: "message cannot be nil",
		},
		{
			name: "invalid authority",
			input: &types.MsgUpdateParams{
				Authority: "invalid",
				Params:    params,
			},
			expErr:    true,
			expErrMsg: "invalid authority",
		},
		{
			name: "invalid empty params",
			input: &types.MsgUpdateParams{
				Authority: authorityStr,
				Params:    types.Params{},
			},
			expErr: true,
		},
		{
			name: "all good",
			input: &types.MsgUpdateParams{
				Authority: authorityStr,
				Params:    params,
			},
			expErr: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ms.UpdateParams(f.ctx, tc.input)

			if tc.expErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expErrMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMsgUpdateParamsRejectsInvalidParamsAsInvalidRequestWithoutWriting(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	initialParams := testRunParams(t)
	require.NoError(t, f.keeper.Params.Set(f.ctx, initialParams))

	authorityStr, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		Authority: authorityStr,
		// Run 默认 operator 和超时时间直接影响执行状态机，非法参数必须按请求错误拒绝且不得落库。
		Params: types.Params{},
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "invalid params should use module invalid request error: %v", err)

	storedParams, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, initialParams, storedParams)
}

func TestMsgUpdateParamsRejectsMalformedAuthorityAsInvalidRequest(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		// 非法 authority 无法通过地址解码，属于请求参数错误，应携带 run 模块错误码。
		Authority: "invalid",
		Params:    testRunParams(t),
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "malformed authority should use module invalid request error: %v", err)
}

func TestMsgUpdateParamsCanonicalizesDefaultRunOperator(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)
	params := testRunParams(t)
	params.DefaultRunOperator = strings.ToUpper(params.DefaultRunOperator)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: params})
	require.NoError(t, err)
	stored, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	// 治理参数也必须收敛为 codec canonical 文本，否则 EVM caller 的小写地址会被原始字符串比较误判为未授权。
	require.Equal(t, testRunOperator(t), stored.DefaultRunOperator)
}
