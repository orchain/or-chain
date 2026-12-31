package keeper

import (
	"context"
	"errors"
	"math"
	"strconv"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/x/resource/types"
)

// ProcessLeaseLifecycle 依次处理 created 激活超时和 active 正常到期。
// 两类队列各有独立的 100 条预算，大量正常到期不会饿死需要退款的激活超时租约，反之亦然。
func (k Keeper) ProcessLeaseLifecycle(ctx context.Context) error {
	if err := k.ExpireCreatedLeaseActivationDeadlines(ctx); err != nil {
		return err
	}
	return k.ExpireEndedLeases(ctx)
}

// ExpireCreatedLeaseActivationDeadlines 有界处理已经到达 activation_deadline 的 created Lease。
func (k Keeper) ExpireCreatedLeaseActivationDeadlines(ctx context.Context) error {
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return err
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	now := sdkCtx.BlockTime().Unix()
	candidates, err := k.collectDueLeaseActivationCandidates(
		sdkCtx,
		now,
		maxLeaseActivationCandidatesPerBlock,
	)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if err := k.processLeaseActivationCandidate(sdkCtx, params, candidate); err != nil {
			return err
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	last := candidates[len(candidates)-1]
	if err := k.LeaseActivationCursorDeadline.Set(sdkCtx, last.K1()); err != nil {
		return types.ErrInternal.Wrapf("failed to save lease activation deadline cursor: %v", err)
	}
	if err := k.LeaseActivationCursorID.Set(sdkCtx, last.K2()); err != nil {
		return types.ErrInternal.Wrapf("failed to save lease activation id cursor: %v", err)
	}
	return nil
}

// ExpireEndedLeases 在区块开始时把已经到期的 active 租约自动推进到 expired。
// 旧状态回填和到期候选检查都有固定上限；任何单条坏业务记录都不能阻塞同批次或后续区块的健康租约。
func (k Keeper) ExpireEndedLeases(ctx context.Context) error {
	params, err := k.Params.Get(ctx)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to load params: %v", err)
	}
	if err := params.Validate(); err != nil {
		return types.ErrInternal.Wrap(err.Error())
	}

	sdkCtx := sdk.UnwrapSDKContext(ctx)
	now := sdkCtx.BlockTime().Unix()
	indexReady, err := k.backfillLeaseLifecycleIndexes(sdkCtx, params)
	if err != nil {
		return err
	}
	if !indexReady {
		// 旧链回填未完成时占用计数仍是局部值，不能提前释放容量；本块工作到固定回填批次即停止。
		return nil
	}

	candidates, err := k.collectDueLeaseExpiryCandidates(sdkCtx, now, maxLeaseExpiryCandidatesPerBlock)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if err := k.processLeaseExpiryCandidate(sdkCtx, candidate); err != nil {
			return err
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	// 游标记录“已检查”而非“已成功”的最后候选；失败项保留在队列中，绕行一圈后会重试，
	// 同时下一区块可先处理它后面的正常租约，消除固定队首造成的活性风险。
	last := candidates[len(candidates)-1]
	if err := k.LeaseExpiryCursorEndAt.Set(sdkCtx, last.K1()); err != nil {
		return types.ErrInternal.Wrapf("failed to save lease expiry end_at cursor: %v", err)
	}
	if err := k.LeaseExpiryCursorID.Set(sdkCtx, last.K2()); err != nil {
		return types.ErrInternal.Wrapf("failed to save lease expiry id cursor: %v", err)
	}
	return nil
}

// collectDueLeaseExpiryCandidates 从公平游标之后读取到期项，到达截止键后再从队首环绕。
func (k Keeper) collectDueLeaseExpiryCandidates(
	ctx context.Context,
	now int64,
	limit int,
) ([]collections.Pair[int64, uint64], error) {
	if limit <= 0 {
		return nil, nil
	}
	cutoffKey := collections.Join(now, uint64(math.MaxUint64))
	cursor, hasCursor, err := k.loadLeaseExpiryCursor(ctx)
	if err != nil {
		return nil, err
	}

	candidates := make([]collections.Pair[int64, uint64], 0, limit)
	if hasCursor && compareLeaseExpiryKeys(cursor, cutoffKey) <= 0 {
		// 第一段严格跳过上次最后检查项；第二段包含该边界，使失败项在完整轮转后仍会被重试。
		firstRange := new(collections.Range[collections.Pair[int64, uint64]]).
			StartExclusive(cursor).
			EndInclusive(cutoffKey)
		if err := k.appendLeaseExpiryCandidates(ctx, firstRange, limit, &candidates); err != nil {
			return nil, err
		}
		if len(candidates) < limit {
			wrapRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cursor)
			if err := k.appendLeaseExpiryCandidates(ctx, wrapRange, limit, &candidates); err != nil {
				return nil, err
			}
		}
		return candidates, nil
	}

	// 没有完整游标，或异常时间回退使游标落在当前截止键之后时，从最早到期候选重新开始。
	initialRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cutoffKey)
	if err := k.appendLeaseExpiryCandidates(ctx, initialRange, limit, &candidates); err != nil {
		return nil, err
	}
	return candidates, nil
}

// collectDueLeaseActivationCandidates 从独立公平游标读取到期的 created Lease。
func (k Keeper) collectDueLeaseActivationCandidates(
	ctx context.Context,
	now int64,
	limit int,
) ([]collections.Pair[int64, uint64], error) {
	if limit <= 0 {
		return nil, nil
	}
	cutoffKey := collections.Join(now, uint64(math.MaxUint64))
	cursor, hasCursor, err := k.loadLeaseActivationCursor(ctx)
	if err != nil {
		return nil, err
	}
	candidates := make([]collections.Pair[int64, uint64], 0, limit)
	if hasCursor && compareLeaseExpiryKeys(cursor, cutoffKey) <= 0 {
		firstRange := new(collections.Range[collections.Pair[int64, uint64]]).
			StartExclusive(cursor).
			EndInclusive(cutoffKey)
		if err := k.appendLeaseActivationCandidates(ctx, firstRange, limit, &candidates); err != nil {
			return nil, err
		}
		if len(candidates) < limit {
			wrapRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cursor)
			if err := k.appendLeaseActivationCandidates(ctx, wrapRange, limit, &candidates); err != nil {
				return nil, err
			}
		}
		return candidates, nil
	}
	initialRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cutoffKey)
	if err := k.appendLeaseActivationCandidates(ctx, initialRange, limit, &candidates); err != nil {
		return nil, err
	}
	return candidates, nil
}

// appendLeaseActivationCandidates 最多读取 limit 个激活超时候选。
func (k Keeper) appendLeaseActivationCandidates(
	ctx context.Context,
	rng collections.Ranger[collections.Pair[int64, uint64]],
	limit int,
	candidates *[]collections.Pair[int64, uint64],
) error {
	iterator, err := k.LeaseActivationDeadlineQueue.Iterate(ctx, rng)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to iterate lease activation queue: %v", err)
	}
	for iterator.Valid() && len(*candidates) < limit {
		key, err := iterator.Key()
		if err != nil {
			_ = iterator.Close()
			return types.ErrInternal.Wrapf("failed to decode lease activation queue key: %v", err)
		}
		*candidates = append(*candidates, key)
		iterator.Next()
	}
	if err := iterator.Close(); err != nil {
		return types.ErrInternal.Wrapf("failed to close lease activation queue iterator: %v", err)
	}
	return nil
}

// appendLeaseExpiryCandidates 最多追加 limit 个候选；迭代器不会遍历剩余队列，因此单块读取量固定有界。
func (k Keeper) appendLeaseExpiryCandidates(
	ctx context.Context,
	rng collections.Ranger[collections.Pair[int64, uint64]],
	limit int,
	candidates *[]collections.Pair[int64, uint64],
) error {
	iterator, err := k.LeaseExpiryQueue.Iterate(ctx, rng)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to iterate lease expiry queue: %v", err)
	}
	for iterator.Valid() && len(*candidates) < limit {
		key, err := iterator.Key()
		if err != nil {
			_ = iterator.Close()
			return types.ErrInternal.Wrapf("failed to decode lease expiry queue key: %v", err)
		}
		*candidates = append(*candidates, key)
		iterator.Next()
	}
	if err := iterator.Close(); err != nil {
		return types.ErrInternal.Wrapf("failed to close lease expiry queue iterator: %v", err)
	}
	return nil
}

// loadLeaseExpiryCursor 把两个标量 Item 合并为 (end_at, lease_id) 游标，并兼容升级前完全缺失的状态。
func (k Keeper) loadLeaseExpiryCursor(ctx context.Context) (collections.Pair[int64, uint64], bool, error) {
	endAt, endAtErr := k.LeaseExpiryCursorEndAt.Get(ctx)
	leaseID, idErr := k.LeaseExpiryCursorID.Get(ctx)
	endAtMissing := errors.Is(endAtErr, collections.ErrNotFound)
	idMissing := errors.Is(idErr, collections.ErrNotFound)
	if endAtMissing && idMissing {
		return collections.Pair[int64, uint64]{}, false, nil
	}
	if endAtErr != nil && !endAtMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf("failed to load lease expiry end_at cursor: %v", endAtErr)
	}
	if idErr != nil && !idMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf("failed to load lease expiry id cursor: %v", idErr)
	}
	if endAtMissing || idMissing {
		// 只存在半个游标代表历史升级或写入中断；按“尚未扫描”处理，下一批成功候选会覆盖两部分。
		return collections.Pair[int64, uint64]{}, false, nil
	}
	return collections.Join(endAt, leaseID), true, nil
}

// loadLeaseActivationCursor 把两个标量 Item 合并为 (activation_deadline, lease_id) 游标。
func (k Keeper) loadLeaseActivationCursor(ctx context.Context) (collections.Pair[int64, uint64], bool, error) {
	deadline, deadlineErr := k.LeaseActivationCursorDeadline.Get(ctx)
	leaseID, idErr := k.LeaseActivationCursorID.Get(ctx)
	deadlineMissing := errors.Is(deadlineErr, collections.ErrNotFound)
	idMissing := errors.Is(idErr, collections.ErrNotFound)
	if deadlineMissing && idMissing {
		return collections.Pair[int64, uint64]{}, false, nil
	}
	if deadlineErr != nil && !deadlineMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf(
			"failed to load lease activation deadline cursor: %v",
			deadlineErr,
		)
	}
	if idErr != nil && !idMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf(
			"failed to load lease activation id cursor: %v",
			idErr,
		)
	}
	if deadlineMissing || idMissing {
		return collections.Pair[int64, uint64]{}, false, nil
	}
	return collections.Join(deadline, leaseID), true, nil
}

// compareLeaseExpiryKeys 按队列的 (end_at, lease_id) 排序规则比较两个复合键。
func compareLeaseExpiryKeys(left, right collections.Pair[int64, uint64]) int {
	if left.K1() < right.K1() {
		return -1
	}
	if left.K1() > right.K1() {
		return 1
	}
	if left.K2() < right.K2() {
		return -1
	}
	if left.K2() > right.K2() {
		return 1
	}
	return 0
}

// processLeaseExpiryCandidate 校验派生键，并把单条状态流转放进独立 CacheContext。
func (k Keeper) processLeaseExpiryCandidate(
	sdkCtx sdk.Context,
	candidate collections.Pair[int64, uint64],
) error {
	lease, err := k.LeaseRecords.Get(sdkCtx, candidate.K2())
	if errors.Is(err, collections.ErrNotFound) {
		// 孤立键没有主记录可推进，直接删除即可；它不应阻塞同批次后续健康租约。
		return k.removeLeaseExpiryCandidate(sdkCtx, candidate)
	}
	if err != nil {
		// 主记录无法解码时不能安全修改余额或容量；只移除派生键保护共识活性，主记录保留给显式迁移修复。
		return k.removeLeaseExpiryCandidate(sdkCtx, candidate)
	}
	if lease.LeaseId != candidate.K2() || !leaseCanExpireAutomatically(lease.Status) {
		return k.removeLeaseExpiryCandidate(sdkCtx, candidate)
	}
	if lease.EndAt != candidate.K1() {
		if err := k.removeLeaseExpiryCandidate(sdkCtx, candidate); err != nil {
			return err
		}
		// 主记录仍为 active 但到期时间已被合法迁移时，把索引移到真实位置；不能沿用旧键提前释放容量。
		if err := k.LeaseExpiryQueue.Set(sdkCtx, leaseExpiryKey(lease)); err != nil {
			return types.ErrInternal.Wrapf("failed to repair lease expiry index for lease %d: %v", lease.LeaseId, err)
		}
		return nil
	}

	cacheCtx, writeCache := sdkCtx.CacheContext()
	// v5 链只接受带完整直接付款快照的 Lease；自然到期只更新状态和容量，禁止再次移动资金。
	_, transitionErr := k.expireActiveLease(cacheCtx, lease)
	if transitionErr != nil {
		// 缺失资源、坏容量等单条历史状态只回滚自身缓存；候选键继续保留，公平游标绕行一圈后再重试。
		return nil
	}
	// Cosmos SDK 的 CacheContext 提交会同时合并 KV 写入和事件；只有完整状态流转成功后才执行。
	writeCache()
	return nil
}

// processLeaseActivationCandidate 校验激活截止派生键，并在独立 CacheContext 中完成退款终态。
func (k Keeper) processLeaseActivationCandidate(
	sdkCtx sdk.Context,
	params types.Params,
	candidate collections.Pair[int64, uint64],
) error {
	lease, err := k.LeaseRecords.Get(sdkCtx, candidate.K2())
	if errors.Is(err, collections.ErrNotFound) || err != nil {
		return k.removeLeaseActivationCandidate(sdkCtx, candidate)
	}
	if lease.LeaseId != candidate.K2() || lease.Status != types.LeaseStatusCreated {
		return k.removeLeaseActivationCandidate(sdkCtx, candidate)
	}
	if lease.ActivationDeadline != candidate.K1() {
		if err := k.removeLeaseActivationCandidate(sdkCtx, candidate); err != nil {
			return err
		}
		if err := k.LeaseActivationDeadlineQueue.Set(
			sdkCtx,
			collections.Join(lease.ActivationDeadline, lease.LeaseId),
		); err != nil {
			return types.ErrInternal.Wrapf("failed to repair lease activation index for lease %d: %v", lease.LeaseId, err)
		}
		return nil
	}

	cacheCtx, writeCache := sdkCtx.CacheContext()
	lease.Operator = params.DefaultResourceOperator
	cancelled, refunded, err := k.cancelCreatedLease(
		cacheCtx,
		lease,
		types.TerminationReasonActivationTimeout,
	)
	if err != nil {
		// 单条退款或状态损坏只回滚该候选；游标继续前进，避免坏头部阻塞其他用户退款。
		return nil
	}
	msgServer{Keeper: k}.emitLeaseRefundedEvent(cacheCtx, cancelled, refunded)
	cacheCtx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeLeaseCancelled,
		sdk.NewAttribute(types.AttributeKeyLeaseID, strconv.FormatUint(cancelled.LeaseId, 10)),
		sdk.NewAttribute(types.AttributeKeyResourceID, strconv.FormatUint(cancelled.ResourceId, 10)),
		sdk.NewAttribute(types.AttributeKeyReason, cancelled.TerminationReason),
	))
	writeCache()
	return nil
}

// removeLeaseExpiryCandidate 删除坏的派生键，并统一把底层存储错误包装为模块内部错误。
func (k Keeper) removeLeaseExpiryCandidate(ctx context.Context, candidate collections.Pair[int64, uint64]) error {
	if err := k.LeaseExpiryQueue.Remove(ctx, candidate); err != nil {
		return types.ErrInternal.Wrapf("failed to remove stale lease expiry index for lease %d: %v", candidate.K2(), err)
	}
	return nil
}

// removeLeaseActivationCandidate 删除无主记录或状态已经变化的 stale 激活截止键。
func (k Keeper) removeLeaseActivationCandidate(
	ctx context.Context,
	candidate collections.Pair[int64, uint64],
) error {
	if err := k.LeaseActivationDeadlineQueue.Remove(ctx, candidate); err != nil {
		return types.ErrInternal.Wrapf(
			"failed to remove stale lease activation index for lease %d: %v",
			candidate.K2(),
			err,
		)
	}
	return nil
}

func leaseCanExpireAutomatically(status string) bool {
	return status == types.LeaseStatusActive
}
