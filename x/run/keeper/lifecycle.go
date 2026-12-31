package keeper

import (
	"context"
	"errors"
	"math"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/x/run/types"
)

const (
	// maxTimedOutRunsPerBlock 限制每块最多终结多少条超时 Run，避免 BeginBlock 工作量无界增长。
	maxTimedOutRunsPerBlock = 100
)

// FailTimedOutRuns 在区块开始时把超时的 pending/running Run 自动收敛为 failed。
func (k Keeper) FailTimedOutRuns(ctx context.Context) error {
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return err
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	currentTime := sdkCtx.BlockTime().Unix()
	if currentTime < 0 {
		return types.ErrInternal.Wrap("current block time must not be negative")
	}
	// 新链 Genesis 会通过 SetRun 完整建立绝对过期索引，不再扫描主表，也不再用区块高度推导业务时间。
	return k.processRunExpiryQueue(sdkCtx, params, currentTime)
}

// processRunExpiryQueue 只读取 expires_at 已到的候选，并按持久化游标公平轮转。
func (k Keeper) processRunExpiryQueue(sdkCtx sdk.Context, params types.Params, currentTime int64) error {
	candidates, err := k.collectDueRunExpiryCandidates(sdkCtx, currentTime, maxTimedOutRunsPerBlock)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if err := k.processRunExpiryCandidate(sdkCtx, params, currentTime, candidate); err != nil {
			return err
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	last := candidates[len(candidates)-1]
	if err := k.RunExpiryCursorAt.Set(sdkCtx, last.K1()); err != nil {
		return types.ErrInternal.Wrapf("failed to save run expiry time cursor: %v", err)
	}
	if err := k.RunExpiryCursorID.Set(sdkCtx, last.K2()); err != nil {
		return types.ErrInternal.Wrapf("failed to save run expiry id cursor: %v", err)
	}
	return nil
}

// collectDueRunExpiryCandidates 从游标之后开始，走到当前时间截止键后再从队首环绕。
func (k Keeper) collectDueRunExpiryCandidates(
	ctx context.Context,
	currentTime int64,
	limit int,
) ([]collections.Pair[int64, uint64], error) {
	if limit <= 0 {
		return nil, nil
	}
	cutoffKey := collections.Join(currentTime, uint64(math.MaxUint64))
	cursor, hasCursor, err := k.loadRunExpiryCursor(ctx)
	if err != nil {
		return nil, err
	}

	candidates := make([]collections.Pair[int64, uint64], 0, limit)
	if hasCursor && compareRunExpiryKeys(cursor, cutoffKey) <= 0 {
		// 第一段严格从游标之后开始，第二段包含游标本身；
		// 即使某条坏记录暂时无法终结，也不会永久阻塞后面的健康 Run。
		firstRange := new(collections.Range[collections.Pair[int64, uint64]]).
			StartExclusive(cursor).
			EndInclusive(cutoffKey)
		if err := k.appendRunExpiryCandidates(ctx, firstRange, limit, &candidates); err != nil {
			return nil, err
		}
		if len(candidates) < limit {
			wrapRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cursor)
			if err := k.appendRunExpiryCandidates(ctx, wrapRange, limit, &candidates); err != nil {
				return nil, err
			}
		}
		return candidates, nil
	}

	initialRange := new(collections.Range[collections.Pair[int64, uint64]]).EndInclusive(cutoffKey)
	if err := k.appendRunExpiryCandidates(ctx, initialRange, limit, &candidates); err != nil {
		return nil, err
	}
	return candidates, nil
}

func (k Keeper) appendRunExpiryCandidates(
	ctx context.Context,
	rng collections.Ranger[collections.Pair[int64, uint64]],
	limit int,
	candidates *[]collections.Pair[int64, uint64],
) error {
	iterator, err := k.RunExpiryQueue.Iterate(ctx, rng)
	if err != nil {
		return types.ErrInternal.Wrapf("failed to iterate run expiry queue: %v", err)
	}
	for iterator.Valid() && len(*candidates) < limit {
		key, err := iterator.Key()
		if err != nil {
			_ = iterator.Close()
			return types.ErrInternal.Wrapf("failed to decode run expiry queue key: %v", err)
		}
		*candidates = append(*candidates, key)
		iterator.Next()
	}
	if err := iterator.Close(); err != nil {
		return types.ErrInternal.Wrapf("failed to close run expiry queue iterator: %v", err)
	}
	return nil
}

// loadRunExpiryCursor 将两个标量 Item 组合为复合游标；两个键都不存在表示尚未扫描。
func (k Keeper) loadRunExpiryCursor(ctx context.Context) (collections.Pair[int64, uint64], bool, error) {
	expiresAt, expiresAtErr := k.RunExpiryCursorAt.Get(ctx)
	runID, idErr := k.RunExpiryCursorID.Get(ctx)
	expiresAtMissing := errors.Is(expiresAtErr, collections.ErrNotFound)
	idMissing := errors.Is(idErr, collections.ErrNotFound)
	if expiresAtMissing && idMissing {
		return collections.Pair[int64, uint64]{}, false, nil
	}
	if expiresAtErr != nil && !expiresAtMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf("failed to load run expiry time cursor: %v", expiresAtErr)
	}
	if idErr != nil && !idMissing {
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrapf("failed to load run expiry id cursor: %v", idErr)
	}
	if expiresAtMissing || idMissing {
		// 复合游标只存在一半说明派生状态损坏；继续扫描可能造成不公平轮转。
		return collections.Pair[int64, uint64]{}, false, types.ErrInternal.Wrap("incomplete run expiry cursor")
	}
	return collections.Join(expiresAt, runID), true, nil
}

func compareRunExpiryKeys(left, right collections.Pair[int64, uint64]) int {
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

// processRunExpiryCandidate 校验索引与主记录一致性，并原子地把超时 Run 置为 failed。
func (k Keeper) processRunExpiryCandidate(
	sdkCtx sdk.Context,
	params types.Params,
	currentTime int64,
	candidate collections.Pair[int64, uint64],
) error {
	run, err := k.Runs.Get(sdkCtx, candidate.K2())
	if errors.Is(err, collections.ErrNotFound) {
		return k.RunExpiryQueue.Remove(sdkCtx, candidate)
	}
	if err != nil {
		// 主记录无法解码时不能安全执行状态机；移除派生索引保护共识活性，
		// 原始主记录仍保留，等待显式数据修复。
		return k.RunExpiryQueue.Remove(sdkCtx, candidate)
	}
	if run.RunId != candidate.K2() || !runCanTimeout(run.Status) || run.ExpiresAt <= run.CreatedAt {
		return k.RunExpiryQueue.Remove(sdkCtx, candidate)
	}
	if run.ExpiresAt != candidate.K1() {
		if err := k.RunExpiryQueue.Remove(sdkCtx, candidate); err != nil {
			return types.ErrInternal.Wrapf("failed to remove stale run expiry index: %v", err)
		}
		if err := k.RunExpiryQueue.Set(sdkCtx, runExpiryQueueKey(run)); err != nil {
			return types.ErrInternal.Wrapf("failed to repair run expiry index: %v", err)
		}
		return nil
	}
	if currentTime < run.ExpiresAt {
		// 正常范围查询不会返回未来候选；仍复核主记录，防止损坏索引导致 Run 提前失败。
		return nil
	}

	cacheCtx, writeCache := sdkCtx.CacheContext()
	if _, err := NewMsgServerImpl(k).UpdateRunStatus(cacheCtx, &types.MsgUpdateRunStatus{
		Operator: params.DefaultRunOperator,
		RunId:    run.RunId,
		Status:   types.RunStatusFailed,
	}); err != nil {
		// 单条损坏 Run 不应停链；不提交缓存即可保留原记录，
		// 公平游标会让后续候选先处理，之后再轮转重试本条。
		return nil
	}
	writeCache()
	return nil
}

func runCanTimeout(status string) bool {
	return status == types.RunStatusPending || status == types.RunStatusRunning
}
