package keeper

import (
	"context"

	"orchain/x/registry/types"
)

func (m msgServer) UpdateParams(ctx context.Context, req *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if req == nil {
		// 参数更新是链上写入口，nil 请求应和其他 Msg 一样被显式拒绝，而不是解引用崩溃。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	// authority 不仅要能通过 Bech32 解码，还必须是非零的 20 字节 Origins 地址。
	// 统一复用 canonicalAddress，避免全零地址被当作普通的“签名人不匹配”，并确保所有治理入口遵守同一地址规则。
	canonicalAuthority, err := canonicalAddress(m.addressCodec, "authority", req.Authority)
	if err != nil {
		return nil, err
	}
	// 消息的 authority 字段仍由 SDK 验证真实签名；业务权限从同一上下文读取当前 Admin。
	if err := m.adminKeeper.RequireAdmin(ctx, canonicalAuthority); err != nil {
		return nil, err
	}

	if err := req.Params.Validate(); err != nil {
		// 参数字段校验失败应归类为 registry 请求错误，避免客户端只看到无模块码的裸错误。
		return nil, types.ErrInvalidRequest.Wrap(err.Error())
	}

	// 读侧和更新侧都按当前 Params 校验历史记录；收紧前必须先证明目录仍合法，
	// 否则一次合法管理交易就会使详情、列表、所有者更新和 Genesis 导出同时失败。
	if err := m.validateParamsAgainstStoredRegistry(ctx, req.Params); err != nil {
		return nil, err
	}
	if err := m.Params.Set(ctx, req.Params); err != nil {
		return nil, err
	}

	return &types.MsgUpdateParamsResponse{}, nil
}

// validateParamsAgainstStoredRegistry 仅在相关文本上限缩紧时检查对应目录。
// 遍历和记录解码均使用 SDK 计量存储；Gas 不足会使整笔交易失败，不会提交部分参数。
// 检查期间不写状态，只有全部 Agent/Workflow 兼容后调用方才保存新 Params。
func (k Keeper) validateParamsAgainstStoredRegistry(ctx context.Context, next types.Params) error {
	previous, err := k.Params.Get(ctx)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to load current params: %v", err)
	}
	if next.MaxAgentNameLength < previous.MaxAgentNameLength ||
		next.MaxAgentSummaryLength < previous.MaxAgentSummaryLength ||
		next.MaxAgentTypeLength < previous.MaxAgentTypeLength ||
		next.MaxCoverUriLength < previous.MaxCoverUriLength ||
		next.MaxMetadataUriLength < previous.MaxMetadataUriLength {
		if err := k.Agents.Walk(ctx, nil, func(id uint64, agent types.Agent) (bool, error) {
			if err := validateStoredAgentForRead(k.addressCodec, next, agent); err != nil {
				return true, types.ErrInvalidRequest.Wrapf("params incompatible with agent %d: %v", id, err)
			}
			return false, nil
		}); err != nil {
			return err
		}
	}
	if next.MaxWorkflowNameLength < previous.MaxWorkflowNameLength ||
		next.MaxWorkflowSummaryLength < previous.MaxWorkflowSummaryLength ||
		next.MaxMetadataUriLength < previous.MaxMetadataUriLength {
		if err := k.Workflows.Walk(ctx, nil, func(id uint64, workflow types.Workflow) (bool, error) {
			if err := validateStoredWorkflowForRead(k.addressCodec, next, workflow); err != nil {
				return true, types.ErrInvalidRequest.Wrapf("params incompatible with workflow %d: %v", id, err)
			}
			return false, nil
		}); err != nil {
			return err
		}
	}
	return nil
}
