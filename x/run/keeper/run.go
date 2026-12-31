package keeper

import (
	"context"
	"errors"
	"math"

	"cosmossdk.io/collections"
	"github.com/cosmos/cosmos-sdk/types/query"

	"orchain/x/run/types"
)

// GetRun 按主键读取 Run。
func (k Keeper) GetRun(ctx context.Context, runID uint64) (types.Run, error) {
	run, err := k.Runs.Get(ctx, runID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.Run{}, types.ErrRunNotFound.Wrapf("run_id %d", runID)
	}
	if err != nil {
		// Run 主表存在但无法解码时必须返回底层错误，不能把账单/执行状态损坏伪装成 not found。
		return types.Run{}, err
	}
	if run.RunId != runID {
		// Runs 表 key 和 value.RunId 同时参与状态回写、事件和查询；
		// 不一致会把一次 key=1 的状态更新写成 key=2，必须按内部状态损坏处理。
		return types.Run{}, types.ErrInternal.Wrapf("run_id mismatch: key %d value %d", runID, run.RunId)
	}
	return run, nil
}

// SetRun 保存 Run 主记录。
func (k Keeper) SetRun(ctx context.Context, run types.Run) error {
	if run.ExpiresAt <= run.CreatedAt {
		return types.ErrInternal.Wrapf(
			"run expires_at %d must be greater than created_at %d",
			run.ExpiresAt,
			run.CreatedAt,
		)
	}
	previous, err := k.Runs.Get(ctx, run.RunId)
	if err != nil && !errors.Is(err, collections.ErrNotFound) {
		return err
	}
	if err == nil && previous.ExpiresAt != run.ExpiresAt {
		// expires_at 是创建时根据当时 Params 固化的协议快照；状态回写、治理改参和账单更新都不能延长或缩短旧 Run。
		return types.ErrInternal.Wrapf(
			"run expires_at is immutable: previous %d new %d",
			previous.ExpiresAt,
			run.ExpiresAt,
		)
	}
	if err == nil && runCanTimeout(previous.Status) && previous.ExpiresAt > previous.CreatedAt {
		// 状态变化前先移除旧索引；KeySet.Remove 对不存在的键是幂等的。
		if err := k.RunExpiryQueue.Remove(ctx, runExpiryQueueKey(previous)); err != nil {
			return err
		}
	}

	if err := k.Runs.Set(ctx, run.RunId, run); err != nil {
		return err
	}
	if runCanTimeout(run.Status) {
		// 仅 pending/running Run 需要参与 BeginBlock 超时检查；终态不保留索引，
		// 这样历史 Run 数量增长不会放大每块扫描成本。
		if err := k.RunExpiryQueue.Set(ctx, runExpiryQueueKey(run)); err != nil {
			return err
		}
	}
	return nil
}

// runExpiryQueueKey 使用绝对过期时间优先、Run ID 次序的稳定复合键。
func runExpiryQueueKey(run types.Run) collections.Pair[int64, uint64] {
	return collections.Join(run.ExpiresAt, run.RunId)
}

// nextRunID 读取并递增 Run 自增 ID。
func (k Keeper) nextRunID(ctx context.Context) (uint64, error) {
	id, err := k.nextRunIDCandidate(ctx)
	if err != nil {
		return 0, err
	}
	if err := k.NextRunID.Set(ctx, id+1); err != nil {
		return 0, err
	}
	return id, nil
}

func (k Keeper) nextRunIDCandidate(ctx context.Context) (uint64, error) {
	id, err := k.NextRunID.Get(ctx)
	missingSequence := errors.Is(err, collections.ErrNotFound)
	if err != nil && !missingSequence {
		// next_run_id 坏值不能按未初始化处理，否则创建 Run 会重新使用旧主键并污染账单。
		return 0, err
	}
	if missingSequence {
		// 本次协议升级通过重置链发布，Genesis 必须显式初始化序列；
		// 运行时缺失说明状态损坏，不能扫描历史主表猜测下一个 ID。
		return 0, types.ErrInternal.Wrap("next_run_id is not initialized")
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_run_id must be positive")
	}
	if id == math.MaxUint64 {
		// Run ID 是链上执行流水主键，不能让 next_run_id 溢出回绕成非法的 0。
		return 0, types.ErrOverflow.Wrap("next_run_id overflow")
	}
	occupied, err := k.Runs.Has(ctx, id)
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to check next_run_id %d: %v", id, err)
	}
	if occupied {
		// 候选主键已存在说明序列状态倒退；在托管用户 OR 前以 O(1) 主键查询阻止覆盖，
		// 无需为防御该坏状态把正常创建退化成 O(历史 Run 数量) 的全表扫描。
		return 0, types.ErrInternal.Wrapf("next_run_id %d already exists", id)
	}
	return id, nil
}

func (k Keeper) ensureNextRunIDAvailable(ctx context.Context) error {
	_, err := k.nextRunIDCandidate(ctx)
	return err
}

func (k Keeper) requireBankKeeper() error {
	if k.bankKeeper == nil {
		return types.ErrInternal.Wrap("bank keeper is not configured")
	}
	return nil
}

func (k Keeper) loadParamsForRead(ctx context.Context) (types.Params, error) {
	params, err := k.Params.Get(ctx)
	if err != nil {
		if !errors.Is(err, collections.ErrNotFound) {
			return types.Params{}, types.ErrInternal.Wrapf("failed to load params: %v", err)
		}
		// 查询路径兼容旧状态缺少 Params 的场景，使用默认状态机参数解释已有 Run。
		params = types.DefaultParams()
	}
	if err := params.Validate(); err != nil {
		return types.Params{}, types.ErrInternal.Wrap(err.Error())
	}
	return params, nil
}

// paginateRuns 复用 SDK collection pagination，并按调用方传入的条件过滤。
func (k Keeper) paginateRuns(ctx context.Context, pageReq *query.PageRequest, predicate func(types.Run) (bool, error), newestFirst bool) ([]types.Run, *query.PageResponse, error) {
	// 当前通过 predicate 做内存过滤，适合演示规模；生产大数据量时应补 creator/target/operator 索引。
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	filter := func(id uint64, run types.Run) (bool, error) {
		if run.RunId != id {
			// Run 分页是前端和索引器同步执行流水的入口，必须拒绝 key/value run_id 漂移。
			return false, types.ErrInternal.Wrapf("run_id mismatch: key %d value %d", id, run.RunId)
		}
		if err := validateStoredRunForRead(k.addressCodec, params, run); err != nil {
			return false, err
		}
		if predicate != nil {
			return predicate(run)
		}
		return true, nil
	}
	if pageReq == nil {
		pageReq = &query.PageRequest{}
	}
	if pageReq.Offset > 0 && len(pageReq.Key) > 0 {
		return nil, nil, types.ErrInvalidRequest.Wrap("pagination key and offset cannot be used together")
	}

	// CollectionFilteredPaginate 会先按全局记录应用 offset、再执行 predicate；
	// 对 creator/target/operator 查询这会跳过无关 Run，并把 total 算大，因此这里把 offset 改为“匹配记录”计数。
	requestedOffset := pageReq.Offset
	countTotal := pageReq.CountTotal || pageReq.Limit == 0
	skippedMatches := uint64(0)
	if predicate != nil && requestedOffset > 0 {
		originalFilter := filter
		filter = func(id uint64, run types.Run) (bool, error) {
			include, err := originalFilter(id, run)
			if err != nil || !include {
				return include, err
			}
			if skippedMatches < requestedOffset {
				skippedMatches++
				return false, nil
			}
			return true, nil
		}
		cp := *pageReq
		cp.Offset = 0
		pageReq = &cp
	}
	if newestFirst {
		cp := *pageReq
		cp.Reverse = true
		pageReq = &cp
	}

	runs, pageRes, err := query.CollectionFilteredPaginate(
		ctx,
		k.Runs,
		pageReq,
		filter,
		func(_ uint64, run types.Run) (types.Run, error) {
			// 分页可读取旧版本保存的合法大写 Bech32；响应统一返回 canonical actor，避免索引器把同一账户拆成两个身份。
			return canonicalizeStoredRunActors(k.addressCodec, run)
		},
	)
	if err != nil {
		return nil, nil, err
	}
	if countTotal && pageRes != nil {
		// SDK 只统计 offset 之后被 predicate 接受的记录，补回已跳过的匹配数量才是真实总数。
		pageRes.Total += skippedMatches
	}
	return runs, pageRes, nil
}
