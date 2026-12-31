package keeper

import (
	"context"
	"strconv"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/x/resource/types"
)

// ActivateLease 由当前默认资源执行器确认服务器已经真实开通，并把全部租金一次性转给 Lease 固化的 payee。
func (m msgServer) ActivateLease(ctx context.Context, msg *types.MsgActivateLease) (*types.MsgActivateLeaseResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateOperator(m.addressCodec, params, msg.Operator)
	if err != nil {
		return nil, err
	}
	if msg.LeaseId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("lease_id must be positive")
	}
	lease, err := m.GetLeaseRecord(ctx, msg.LeaseId)
	if err != nil {
		return nil, err
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return nil, err
	}
	if lease.Status != types.LeaseStatusCreated {
		// 只有 created 状态仍持有托管款；先检查状态可同时阻断重复激活和重复付款。
		return nil, types.ErrInvalidState.Wrapf("only created lease can activate, got %s", lease.Status)
	}

	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	if lease.ActivationDeadline <= 0 {
		return nil, types.ErrInternal.Wrap("created lease activation_deadline must be positive")
	}
	if now >= lease.ActivationDeadline {
		return nil, types.ErrInvalidState.Wrap("lease activation deadline has been reached")
	}
	endAt, err := types.CalculateLeaseEndAt(now, lease.TermSeconds)
	if err != nil {
		return nil, err
	}
	activationKey := collections.Join(lease.ActivationDeadline, lease.LeaseId)
	indexed, err := m.LeaseActivationDeadlineQueue.Has(ctx, activationKey)
	if err != nil {
		return nil, types.ErrInternal.Wrapf("failed to read lease activation index: %v", err)
	}
	if !indexed {
		return nil, types.ErrInternal.Wrapf("lease %d activation deadline index is missing", lease.LeaseId)
	}

	canonicalPayee, err := canonicalPayoutAddress(m.addressCodec, lease.Payee)
	if err != nil {
		return nil, types.ErrInternal.Wrapf("invalid stored lease payee: %v", err)
	}
	payeeBytes, err := m.addressCodec.StringToBytes(canonicalPayee)
	if err != nil {
		return nil, types.ErrInternal.Wrapf("invalid stored lease payee: %v", err)
	}
	if m.bankKeeper == nil {
		return nil, types.ErrInternal.Wrap("bank keeper is not configured")
	}
	if err := m.ensureEscrowPayoutCovered(ctx, lease.TotalPriceUor); err != nil {
		return nil, err
	}

	next := lease
	next.Status = types.LeaseStatusActive
	next.Operator = canonicalOperator
	next.Payee = canonicalPayee
	next.StartAt = now
	next.EndAt = endAt
	next.PaidOutUor = next.TotalPriceUor
	next.UpdatedAt = now
	if err := types.ValidateLeaseFinancialState(next); err != nil {
		return nil, err
	}

	// Bank、负债、Lease 和生命周期索引都运行在同一 Cosmos SDK 缓存事务中；
	// 任一步失败都会整体回滚，绝不能出现“钱包到账但 Lease 仍可再次激活”的双付状态。
	if err := m.bankKeeper.SendCoinsFromModuleToAccount(
		ctx,
		types.ModuleName,
		sdk.AccAddress(payeeBytes),
		sdk.NewCoins(next.TotalPriceUor),
	); err != nil {
		return nil, types.ErrEscrowUnderfunded.Wrapf("failed to pay activated lease: %v", err)
	}
	if err := m.subtractEscrowLiability(ctx, next.TotalPriceUor); err != nil {
		return nil, err
	}
	if err := m.SetLeaseRecord(ctx, next); err != nil {
		return nil, err
	}
	if err := m.LeaseActivationDeadlineQueue.Remove(ctx, activationKey); err != nil {
		return nil, types.ErrInternal.Wrapf("failed to remove lease activation index: %v", err)
	}
	if err := m.assertEscrowCovered(ctx); err != nil {
		return nil, err
	}

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeLeaseActivated,
		sdk.NewAttribute(types.AttributeKeyOperator, canonicalOperator),
		sdk.NewAttribute(types.AttributeKeyLeaseID, strconv.FormatUint(next.LeaseId, 10)),
		sdk.NewAttribute(types.AttributeKeyResourceID, strconv.FormatUint(next.ResourceId, 10)),
		sdk.NewAttribute(types.AttributeKeyPayee, next.Payee),
		sdk.NewAttribute(types.AttributeKeyPaidOutUOR, next.PaidOutUor.String()),
		sdk.NewAttribute(types.AttributeKeyStartAt, strconv.FormatInt(next.StartAt, 10)),
		sdk.NewAttribute(types.AttributeKeyEndAt, strconv.FormatInt(next.EndAt, 10)),
	))
	return &types.MsgActivateLeaseResponse{
		StartAt:    next.StartAt,
		EndAt:      next.EndAt,
		Payee:      next.Payee,
		PaidOutUor: next.PaidOutUor,
	}, nil
}

// CancelLease 仅允许当前默认资源执行器在确认服务器尚未交付后取消 created Lease；
// 交易发送者只负责批准取消，全部托管款始终退给 Lease 中固化的 lessee。
func (m msgServer) CancelLease(ctx context.Context, msg *types.MsgCancelLease) (*types.MsgCancelLeaseResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateOperator(m.addressCodec, params, msg.Creator)
	if err != nil {
		return nil, err
	}
	if msg.LeaseId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("lease_id must be positive")
	}
	lease, err := m.GetLeaseRecord(ctx, msg.LeaseId)
	if err != nil {
		return nil, err
	}
	canonicalLessee, err := canonicalStoredAddress(m.addressCodec, "lease lessee", lease.Lessee)
	if err != nil {
		return nil, err
	}
	if lease.Status != types.LeaseStatusCreated {
		return nil, types.ErrInvalidState.Wrapf("only created lease can be cancelled, got %s", lease.Status)
	}
	// Operator 记录实际批准本次退款的平台账户；Lessee 保持为原租约收款人，
	// 后续 cancelCreatedLease 只能从该链上字段解析退款地址，不能把执行器误当成退款接收者。
	lease.Operator = canonicalOperator
	lease.Lessee = canonicalLessee
	cancelled, refunded, err := m.cancelCreatedLease(
		sdk.UnwrapSDKContext(ctx),
		lease,
		types.TerminationReasonLesseeCancelled,
	)
	if err != nil {
		return nil, err
	}
	m.emitLeaseRefundedEvent(sdk.UnwrapSDKContext(ctx), cancelled, refunded)
	return &types.MsgCancelLeaseResponse{RefundedUor: refunded}, nil
}

// TerminateLease 由当前默认资源执行器按状态严格匹配的原因终止租约。
func (m msgServer) TerminateLease(ctx context.Context, msg *types.MsgTerminateLease) (*types.MsgTerminateLeaseResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateOperator(m.addressCodec, params, msg.Operator)
	if err != nil {
		return nil, err
	}
	if msg.LeaseId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("lease_id must be positive")
	}
	lease, err := m.GetLeaseRecord(ctx, msg.LeaseId)
	if err != nil {
		return nil, err
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return nil, err
	}
	lease.Operator = canonicalOperator
	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()

	var (
		terminated types.LeaseRecord
		refunded   sdk.Coin
	)
	switch lease.Status {
	case types.LeaseStatusCreated:
		if msg.Reason != types.TerminationReasonActivationFailed {
			return nil, types.ErrInvalidTermination.Wrap("created lease only accepts activation_failed")
		}
		terminated, refunded, err = m.cancelCreatedLease(sdk.UnwrapSDKContext(ctx), lease, msg.Reason)
	case types.LeaseStatusActive:
		if msg.Reason != types.TerminationReasonProviderFault &&
			msg.Reason != types.TerminationReasonPlatformEmergency {
			return nil, types.ErrInvalidTermination.Wrap(
				"active lease only accepts provider_fault or platform_emergency",
			)
		}
		if now >= lease.EndAt {
			return nil, types.ErrInvalidState.Wrap("lease has already expired and cannot be terminated")
		}
		terminated, err = m.terminateActiveLease(sdk.UnwrapSDKContext(ctx), lease, msg.Reason)
		refunded = amount.ZeroUORCoin()
	default:
		return nil, types.ErrInvalidState.Wrapf("lease status %s cannot be terminated", lease.Status)
	}
	if err != nil {
		return nil, err
	}
	m.emitLeaseRefundedEvent(sdk.UnwrapSDKContext(ctx), terminated, refunded)
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeLeaseTerminated,
		sdk.NewAttribute(types.AttributeKeyOperator, canonicalOperator),
		sdk.NewAttribute(types.AttributeKeyLeaseID, strconv.FormatUint(terminated.LeaseId, 10)),
		sdk.NewAttribute(types.AttributeKeyResourceID, strconv.FormatUint(terminated.ResourceId, 10)),
		sdk.NewAttribute(types.AttributeKeyReason, terminated.TerminationReason),
		sdk.NewAttribute(types.AttributeKeyPaidOutUOR, terminated.PaidOutUor.String()),
		sdk.NewAttribute(types.AttributeKeyRefundedUOR, refunded.String()),
	))
	return &types.MsgTerminateLeaseResponse{
		RefundedUor: refunded,
		PaidOutUor:  terminated.PaidOutUor,
	}, nil
}

// cancelCreatedLease 结算 created Lease 的全额退款。
// 调用方必须在缓存上下文内执行，保证 Bank、Lease、负债、索引和容量原子提交。
func (k Keeper) cancelCreatedLease(
	ctx sdk.Context,
	lease types.LeaseRecord,
	reason string,
) (types.LeaseRecord, sdk.Coin, error) {
	now := ctx.BlockTime().Unix()
	if lease.Status != types.LeaseStatusCreated {
		return types.LeaseRecord{}, sdk.Coin{}, types.ErrInvalidState.Wrap("lease is not created")
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if err := k.ensureResourceCapacityRefreshable(ctx, types.DefaultParams(), lease.ResourceId); err != nil {
		// 实际 Params 只影响旧生命周期回填检查；全新状态完成迁移后可移除默认参数占位。
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	refund := lease.TotalPriceUor
	if err := k.ensureEscrowPayoutCovered(ctx, refund); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if k.bankKeeper == nil {
		return types.LeaseRecord{}, sdk.Coin{}, types.ErrInternal.Wrap("bank keeper is not configured")
	}
	lesseeBytes, err := k.addressCodec.StringToBytes(lease.Lessee)
	if err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, types.ErrInternal.Wrapf("invalid stored lease lessee: %v", err)
	}

	next := lease
	next.Status = types.LeaseStatusCancelled
	next.PaidOutUor = amount.ZeroUORCoin()
	next.RefundedUor = refund
	next.TerminationReason = reason
	next.UpdatedAt = now
	if reason != types.TerminationReasonLesseeCancelled {
		next.TerminatedAt = now
	}
	if err := types.ValidateLeaseFinancialState(next); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(
		ctx,
		types.ModuleName,
		sdk.AccAddress(lesseeBytes),
		sdk.NewCoins(refund),
	); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, types.ErrEscrowUnderfunded.Wrapf("failed to refund created lease: %v", err)
	}
	if err := k.subtractEscrowLiability(ctx, refund); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if err := k.SetLeaseRecord(ctx, next); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if err := k.LeaseActivationDeadlineQueue.Remove(
		ctx,
		collections.Join(lease.ActivationDeadline, lease.LeaseId),
	); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, types.ErrInternal.Wrapf("failed to remove lease activation index: %v", err)
	}
	if err := k.refreshResourceCapacityStatus(ctx, types.DefaultParams(), lease.ResourceId); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	if err := k.assertEscrowCovered(ctx); err != nil {
		return types.LeaseRecord{}, sdk.Coin{}, err
	}
	return next, refund, nil
}

// terminateActiveLease 记录激活后资源故障终止，并释放资源容量。
// 租金已在激活交易中全额付给 payee，此处禁止访问 Bank 或托管负债，避免产生第二次退款或付款。
func (k Keeper) terminateActiveLease(
	ctx sdk.Context,
	lease types.LeaseRecord,
	reason string,
) (types.LeaseRecord, error) {
	now := ctx.BlockTime().Unix()
	if lease.Status != types.LeaseStatusActive {
		return types.LeaseRecord{}, types.ErrInvalidState.Wrap("lease is not active")
	}
	if now >= lease.EndAt {
		return types.LeaseRecord{}, types.ErrInvalidState.Wrap("lease has already expired")
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.ensureResourceCapacityRefreshable(ctx, types.DefaultParams(), lease.ResourceId); err != nil {
		return types.LeaseRecord{}, err
	}

	next := lease
	next.Status = types.LeaseStatusCancelled
	next.TerminatedAt = now
	next.TerminationReason = reason
	next.UpdatedAt = now
	if err := types.ValidateLeaseFinancialState(next); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.SetLeaseRecord(ctx, next); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.refreshResourceCapacityStatus(ctx, types.DefaultParams(), lease.ResourceId); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.assertEscrowCovered(ctx); err != nil {
		return types.LeaseRecord{}, err
	}
	return next, nil
}

// expireActiveLease 把已经到达 end_at 的 active Lease 固化为正常到期终态。
// 租金在激活时已经全额付出，到期只更新状态和释放容量，不再移动任何资金。
func (k Keeper) expireActiveLease(ctx sdk.Context, lease types.LeaseRecord) (types.LeaseRecord, error) {
	now := ctx.BlockTime().Unix()
	if lease.Status != types.LeaseStatusActive {
		return types.LeaseRecord{}, types.ErrInvalidState.Wrap("lease is not active")
	}
	if now < lease.EndAt {
		return types.LeaseRecord{}, types.ErrInvalidState.Wrap("lease has not reached end_at")
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return types.LeaseRecord{}, err
	}
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.ensureResourceCapacityRefreshable(ctx, params, lease.ResourceId); err != nil {
		return types.LeaseRecord{}, err
	}

	next := lease
	next.Status = types.LeaseStatusExpired
	next.UpdatedAt = now
	if err := types.ValidateLeaseFinancialState(next); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.SetLeaseRecord(ctx, next); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.refreshResourceCapacityStatus(ctx, params, lease.ResourceId); err != nil {
		return types.LeaseRecord{}, err
	}
	if err := k.assertEscrowCovered(ctx); err != nil {
		return types.LeaseRecord{}, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeLeaseExpired,
		sdk.NewAttribute(types.AttributeKeyLeaseID, strconv.FormatUint(next.LeaseId, 10)),
		sdk.NewAttribute(types.AttributeKeyResourceID, strconv.FormatUint(next.ResourceId, 10)),
		sdk.NewAttribute(types.AttributeKeyPayee, next.Payee),
		sdk.NewAttribute(types.AttributeKeyPaidOutUOR, next.PaidOutUor.String()),
	))
	return next, nil
}

// ensureEscrowPayoutCovered 在任何模块转出前同时校验聚合负债和实际 Bank 余额。
func (k Keeper) ensureEscrowPayoutCovered(ctx context.Context, payout sdk.Coin) error {
	if err := amount.ValidateNonNegativeUORCoin("escrow payout", payout); err != nil {
		return types.ErrInternal.Wrap(err.Error())
	}
	liability, err := k.escrowLiability(ctx)
	if err != nil {
		return err
	}
	if liability.Amount.LT(payout.Amount) {
		return types.ErrInternal.Wrapf(
			"escrow liability %s is below payout %s",
			liability.Amount,
			payout.Amount,
		)
	}
	return k.assertEscrowCovered(ctx)
}

// emitLeaseRefundedEvent 发出统一退款流水事件；零退款不制造虚假资金事件。
func (m msgServer) emitLeaseRefundedEvent(ctx sdk.Context, lease types.LeaseRecord, refunded sdk.Coin) {
	if !refunded.Amount.IsPositive() {
		return
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeLeaseRefunded,
		sdk.NewAttribute(types.AttributeKeyLeaseID, strconv.FormatUint(lease.LeaseId, 10)),
		sdk.NewAttribute(types.AttributeKeyResourceID, strconv.FormatUint(lease.ResourceId, 10)),
		sdk.NewAttribute(types.AttributeKeyLessee, lease.Lessee),
		sdk.NewAttribute(types.AttributeKeyPayee, lease.Payee),
		sdk.NewAttribute(types.AttributeKeyRefundedUOR, refunded.String()),
	))
}
