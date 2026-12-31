package keeper_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
)

func TestMsgUpdateParams(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	params := testResourceParams(t)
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
			// 治理参数入口属于链上写交易，nil 请求必须被显式拒绝，不能让节点因为 panic 中断。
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

	initialParams := testResourceParams(t)
	require.NoError(t, f.keeper.Params.Set(f.ctx, initialParams))

	authorityStr, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		Authority: authorityStr,
		// 资源默认 operator 和租赁区块数都是状态机关键参数，非法更新不能写入链上状态。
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
		// 非法 authority 字符串是治理请求格式问题，应保持 resource 模块 ErrInvalidRequest 语义。
		Authority: "invalid",
		Params:    testResourceParams(t),
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "malformed authority should use module invalid request error: %v", err)
}

func TestMsgUpdateParamsRejectsZeroDefaultOperatorWithoutWriting(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)
	initialParams := testResourceParams(t)
	params := initialParams
	params.DefaultResourceOperator = testAddress(t, 0)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: params})

	// 治理 authority 合法也不能把执行权限转给零地址；校验必须发生在 Params.Set 前，
	// 否则所有 created 租约会因没有可签名 operator 而永久卡住。
	require.ErrorContains(t, err, "zero address")
	require.True(t, types.ErrInvalidRequest.Is(err), "zero default operator should be invalid request: %v", err)
	stored, getErr := f.keeper.Params.Get(f.ctx)
	require.NoError(t, getErr)
	require.Equal(t, initialParams, stored)
}

func TestMsgUpdateParamsCanonicalizesDefaultResourceOperator(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)
	operator := testAddress(t, 9)
	params := testResourceParams(t)
	params.DefaultResourceOperator = strings.ToUpper(operator)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: params})
	require.NoError(t, err)
	stored, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	// Params 是后续权限比较和自动过期写回的单一来源，治理更新时必须消除等价 Bech32 的大小写分叉。
	require.Equal(t, operator, stored.DefaultResourceOperator)
}
