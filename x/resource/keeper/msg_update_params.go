package keeper

import (
	"context"

	"orchain/x/resource/types"
)

func (m msgServer) UpdateParams(ctx context.Context, req *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if req == nil {
		// 治理参数消息可能被测试或 keeper 复用直接传 nil，先返回 invalid request 保护节点进程。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	_, err := m.addressCodec.StringToBytes(req.Authority)
	if err != nil {
		// 无法解析 authority 时属于请求格式错误，返回模块错误码便于交易调用方稳定识别。
		return nil, types.ErrInvalidRequest.Wrapf("invalid authority address: %v", err)
	}

	// 通过动态 Admin 权限源校验，Admin 交接后旧钱包立即失效；错误时不得修改参数。
	if err := m.adminKeeper.RequireAdmin(ctx, req.Authority); err != nil {
		return nil, err
	}

	if err := req.Params.Validate(); err != nil {
		// 资源参数会影响租赁状态机，非法治理更新必须以模块请求错误返回且不得继续写状态。
		return nil, types.ErrInvalidRequest.Wrap(err.Error())
	}

	normalizedParams := req.Params
	normalizedParams.DefaultResourceOperator, err = canonicalAddress(m.addressCodec, "default_resource_operator", req.Params.DefaultResourceOperator)
	if err != nil {
		// types.Validate 已检查固定 origins 前缀；Keeper 再用运行时 codec 生成 canonical 文本，消除治理参数的大小写等价分叉。
		return nil, err
	}
	if err := m.Params.Set(ctx, normalizedParams); err != nil {
		return nil, err
	}

	return &types.MsgUpdateParamsResponse{}, nil
}
