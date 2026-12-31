package keeper

import (
	"context"
	"errors"
	"math"

	"cosmossdk.io/collections"

	"orchain/x/resource/types"
)

const (
	// maxLeaseLifecycleBackfillPerBlock 限制旧 v1 LeaseRecords 每块最多回填 1000 条派生索引。
	maxLeaseLifecycleBackfillPerBlock = 1000
	// maxLeaseExpiryCandidatesPerBlock 限制每块最多检查 100 个到期候选；成功、坏索引和流转失败都计入上限。
	maxLeaseExpiryCandidatesPerBlock = 100
	// maxLeaseActivationCandidatesPerBlock 独立限制每块最多检查 100 个 created 激活超时候选。
	maxLeaseActivationCandidatesPerBlock = 100
)

// leaseLifecycleIndexIsReady 返回派生到期队列和占用计数是否已经完整覆盖 LeaseRecords。
func (k Keeper) leaseLifecycleIndexIsReady(ctx context.Context) (bool, error) {
	ready, err := k.LeaseLifecycleIndexReady.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, types.ErrInternal.Wrapf("failed to read lease lifecycle index state: %v", err)
	}
	return ready, nil
}

// leaseLifecycleRecordIsCounted 判断某个 lease_id 在渐进回填期间是否已经计入资源占用派生表。
func (k Keeper) leaseLifecycleRecordIsCounted(ctx context.Context, leaseID uint64) (bool, error) {
	ready, err := k.leaseLifecycleIndexIsReady(ctx)
	if err != nil || ready {
		return ready, err
	}
	cursor, err := k.LeaseLifecycleBackfillCursor.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, types.ErrInternal.Wrapf("failed to read lease lifecycle backfill cursor: %v", err)
	}
	return leaseID <= cursor, nil
}

// leaseExpiryKey 构造按到期时间、租约 ID 稳定排序的唯一队列键。
func leaseExpiryKey(lease types.LeaseRecord) collections.Pair[int64, uint64] {
	return collections.Join(lease.EndAt, lease.LeaseId)
}

// setLeaseRecordWithLifecycleIndexes 在同一状态事务中维护 LeaseRecords 及其两个派生生命周期索引。
func (k Keeper) setLeaseRecordWithLifecycleIndexes(ctx context.Context, lease types.LeaseRecord) error {
	existing, err := k.LeaseRecords.Get(ctx, lease.LeaseId)
	hasExisting := err == nil
	if errors.Is(err, collections.ErrNotFound) {
		hasExisting = false
	} else if err != nil {
		return err
	}
	if hasExisting && existing.LeaseId != lease.LeaseId {
		return types.ErrInternal.Wrapf("lease_id mismatch: key %d value %d", lease.LeaseId, existing.LeaseId)
	}

	counted, err := k.leaseLifecycleRecordIsCounted(ctx, lease.LeaseId)
	if err != nil {
		return err
	}
	oldOccupies := hasExisting && counted && leaseOccupiesCapacity(existing.Status)
	newOccupies := counted && leaseOccupiesCapacity(lease.Status)
	if oldOccupies && (!newOccupies || existing.ResourceId != lease.ResourceId) {
		if err := k.decrementResourceOccupiedCount(ctx, existing.ResourceId); err != nil {
			return err
		}
	}
	if newOccupies && (!oldOccupies || existing.ResourceId != lease.ResourceId) {
		if err := k.incrementResourceOccupiedCount(ctx, lease.ResourceId); err != nil {
			return err
		}
	}

	if hasExisting && leaseCanExpireAutomatically(existing.Status) {
		if err := k.LeaseExpiryQueue.Remove(ctx, leaseExpiryKey(existing)); err != nil {
			return err
		}
	}
	if err := k.LeaseRecords.Set(ctx, lease.LeaseId, lease); err != nil {
		return err
	}
	if leaseCanExpireAutomatically(lease.Status) {
		// 到期队列即使在回填未完成时也同步新写入；KeySet.Set 幂等，后续回填重复遇到同一 active 租约不会重复计数。
		return k.LeaseExpiryQueue.Set(ctx, leaseExpiryKey(lease))
	}
	return nil
}

// resourceOccupiedCount 读取一个资源的派生占用数；没有键等价于零占用。
func (k Keeper) resourceOccupiedCount(ctx context.Context, resourceID uint64) (uint64, error) {
	count, err := k.ResourceOccupiedLeaseCount.Get(ctx, resourceID)
	if errors.Is(err, collections.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to read resource %d occupied lease count: %v", resourceID, err)
	}
	return count, nil
}

// incrementResourceOccupiedCount 为 created/active 租约增加一个资源槽位，并防止 uint64 派生计数回绕。
func (k Keeper) incrementResourceOccupiedCount(ctx context.Context, resourceID uint64) error {
	count, err := k.resourceOccupiedCount(ctx, resourceID)
	if err != nil {
		return err
	}
	if count == math.MaxUint64 {
		return types.ErrOverflow.Wrapf("resource %d occupied lease count overflow", resourceID)
	}
	return k.ResourceOccupiedLeaseCount.Set(ctx, resourceID, count+1)
}

// decrementResourceOccupiedCount 释放一个资源槽位；缺失或零计数表示派生状态已损坏。
func (k Keeper) decrementResourceOccupiedCount(ctx context.Context, resourceID uint64) error {
	count, err := k.resourceOccupiedCount(ctx, resourceID)
	if err != nil {
		return err
	}
	if count == 0 {
		return types.ErrInternal.Wrapf("resource %d occupied lease count underflow", resourceID)
	}
	if count == 1 {
		return k.ResourceOccupiedLeaseCount.Remove(ctx, resourceID)
	}
	return k.ResourceOccupiedLeaseCount.Set(ctx, resourceID, count-1)
}

// backfillLeaseLifecycleIndexes 按 lease_id 升序渐进重建 v1 缺失的到期队列和占用计数。
func (k Keeper) backfillLeaseLifecycleIndexes(ctx context.Context, params types.Params) (bool, error) {
	ready, err := k.leaseLifecycleIndexIsReady(ctx)
	if err != nil || ready {
		return ready, err
	}

	var leaseRange collections.Ranger[uint64]
	cursor, err := k.LeaseLifecycleBackfillCursor.Get(ctx)
	if err == nil {
		leaseRange = new(collections.Range[uint64]).StartExclusive(cursor)
	} else if !errors.Is(err, collections.ErrNotFound) {
		return false, types.ErrInternal.Wrapf("failed to read lease lifecycle backfill cursor: %v", err)
	}

	var (
		processed uint64
		lastID    uint64
		stopped   bool
	)
	err = k.LeaseRecords.Walk(ctx, leaseRange, func(leaseID uint64, lease types.LeaseRecord) (bool, error) {
		if lease.LeaseId != leaseID {
			return true, types.ErrInternal.Wrapf("lease_id mismatch: key %d value %d", leaseID, lease.LeaseId)
		}
		if err := k.validateStoredLeaseForRead(ctx, params, lease); err != nil {
			return true, err
		}
		if leaseOccupiesCapacity(lease.Status) {
			if err := k.incrementResourceOccupiedCount(ctx, lease.ResourceId); err != nil {
				return true, err
			}
		}
		if leaseCanExpireAutomatically(lease.Status) {
			if err := k.LeaseExpiryQueue.Set(ctx, leaseExpiryKey(lease)); err != nil {
				return true, err
			}
		}
		processed++
		lastID = leaseID
		if processed >= maxLeaseLifecycleBackfillPerBlock {
			stopped = true
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return false, err
	}
	if processed > 0 {
		if err := k.LeaseLifecycleBackfillCursor.Set(ctx, lastID); err != nil {
			return false, err
		}
	}
	if stopped {
		return false, nil
	}

	// 遍历自然结束说明所有当前主记录都已计数；同一区块没有并发交易，写 ready 后即可安全消费到期队列。
	// 回填期间尚未消费过到期候选，因此清空公平游标，让首次扫描从当前最早到期键开始。
	if err := k.LeaseExpiryCursorEndAt.Remove(ctx); err != nil {
		return false, err
	}
	if err := k.LeaseExpiryCursorID.Remove(ctx); err != nil {
		return false, err
	}
	if err := k.LeaseLifecycleIndexReady.Set(ctx, true); err != nil {
		return false, err
	}
	if err := k.LeaseLifecycleBackfillCursor.Remove(ctx); err != nil {
		return false, err
	}
	return true, nil
}
