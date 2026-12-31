package keeper

import (
	"context"

	"orchain/x/run/types"
)

func (m msgServer) UpdateParams(ctx context.Context, req *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if req == nil {
		// Run 参数影响 operator 权限和超时规则，nil 更新请求必须被拒绝，避免空指针 panic。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	_, err := m.addressCodec.StringToBytes(req.Authority)
	if err != nil {
		// authority 不是合法链地址时属于请求参数错误，应使用 run 模块 ErrInvalidRequest。
		return nil, types.ErrInvalidRequest.Wrapf("invalid authority address: %v", err)
	}

	// 通过动态 Admin 权限源校验，Admin 交接后旧钱包立即失效；错误时不得修改参数。
	if err := m.adminKeeper.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}

	if err := req.Params.Validate(); err != nil {
		// Run 参数校验失败是治理请求本身无效，使用模块错误码便于交易调用方精确处理。
		return nil, types.ErrInvalidRequest.Wrap(err.Error())
	}

	normalizedParams := req.Params
	normalizedParams.DefaultRunOperator, err = canonicalAddress(m.addressCodec, "default_run_operator", req.Params.DefaultRunOperator)
	if err != nil {
		return nil, err
	}
	// 治理输入可以使用合法的大写 Bech32，但共识状态只保存 codec canonical 文本，避免 operator 权限出现大小写分叉。
	if err := m.Params.Set(ctx, normalizedParams); err != nil {
		return nil, err
	}

	return &types.MsgUpdateParamsResponse{}, nil
}
