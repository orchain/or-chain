package keeper

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"orchain/x/ortokenomics/types"
)

const (
	// maxScheduledExitsPerHeight 限制单个 EndBlock 内执行的退出数量，避免大量 Validator
	// 选择同一高度后让共识处理时间和内存无界增长。当前 MaxValidators 为 1000，100 个/高度
	// 足以让全网最迟在 10 个目标高度内完成分散预约，不需要额外引入批处理游标状态。
	maxScheduledExitsPerHeight = 100
)

// ScheduleExit 允许 Validator Owner 预约未来高度退出自己的全部自委托。
func (m msgServer) ScheduleExit(ctx context.Context, req *types.MsgScheduleExit) (*types.MsgScheduleExitResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	owner, validatorBytes, validator, err := m.validateValidatorOwner(req.Owner, req.ValidatorAddress)
	if err != nil {
		return nil, err
	}
	if req.ExitHeight <= sdk.UnwrapSDKContext(ctx).BlockHeight() {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("exit height must be in the future")
	}
	if _, err := m.stakingKeeper.GetValidator(ctx, sdk.ValAddress(validatorBytes)); err != nil {
		return nil, fmt.Errorf("validator does not exist: %w", err)
	}
	exists, err := m.ScheduledExits.Has(ctx, validator)
	if err != nil {
		return nil, fmt.Errorf("check scheduled exit: %w", err)
	}
	if exists {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("validator already has a scheduled exit")
	}
	count, err := m.scheduledExitCountAtHeight(ctx, req.ExitHeight)
	if err != nil {
		return nil, err
	}
	if count >= maxScheduledExitsPerHeight {
		return nil, sdkerrors.ErrInvalidRequest.Wrapf(
			"scheduled exit height %d has reached capacity %d",
			req.ExitHeight,
			maxScheduledExitsPerHeight,
		)
	}
	exit := types.ScheduledExit{Owner: owner, ValidatorAddress: validator, ExitHeight: req.ExitHeight}
	if err := m.ScheduledExits.Set(ctx, validator, exit); err != nil {
		return nil, fmt.Errorf("store scheduled exit: %w", err)
	}
	if err := m.ScheduledExitQueue.Set(ctx, collections.Join(req.ExitHeight, validator)); err != nil {
		return nil, fmt.Errorf("index scheduled exit: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_exit_scheduled",
		sdk.NewAttribute("owner", owner),
		sdk.NewAttribute("validator", validator),
		sdk.NewAttribute("exit_height", fmt.Sprint(req.ExitHeight)),
	)
	return &types.MsgScheduleExitResponse{}, nil
}

// CancelScheduledExit 允许 Owner 在目标高度前取消尚未执行的计划。
func (m msgServer) CancelScheduledExit(ctx context.Context, req *types.MsgCancelScheduledExit) (*types.MsgCancelScheduledExitResponse, error) {
	if req == nil {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("request cannot be nil")
	}
	owner, _, validator, err := m.validateValidatorOwner(req.Owner, req.ValidatorAddress)
	if err != nil {
		return nil, err
	}
	exit, err := m.ScheduledExits.Get(ctx, validator)
	if err != nil {
		return nil, fmt.Errorf("scheduled exit does not exist: %w", err)
	}
	if exit.Owner != owner {
		return nil, sdkerrors.ErrUnauthorized.Wrap("signer is not scheduled exit owner")
	}
	if sdk.UnwrapSDKContext(ctx).BlockHeight() >= exit.ExitHeight {
		return nil, sdkerrors.ErrInvalidRequest.Wrap("scheduled exit is already due and cannot be cancelled")
	}
	if err := m.ScheduledExitQueue.Remove(ctx, collections.Join(exit.ExitHeight, validator)); err != nil {
		return nil, fmt.Errorf("remove scheduled exit index: %w", err)
	}
	if err := m.ScheduledExits.Remove(ctx, validator); err != nil {
		return nil, fmt.Errorf("remove scheduled exit: %w", err)
	}
	emitTokenomicsEvent(ctx, "ortokenomics_exit_cancelled",
		sdk.NewAttribute("owner", owner),
		sdk.NewAttribute("validator", validator),
	)
	return &types.MsgCancelScheduledExitResponse{}, nil
}

// ProcessScheduledExits 在目标高度的 EndBlock 退出 Owner 自委托。
// 用户可改变的 Staking 状态绝不能把错误返回给共识层：委托已经不存在时按幂等成功清理；
// Undelegate 暂时失败时顺延到下一个有容量的高度。只有本模块存储或既有预约数据损坏才返回错误。
func (k Keeper) ProcessScheduledExits(ctx context.Context) error {
	height := sdk.UnwrapSDKContext(ctx).BlockHeight()
	iterator, err := k.ScheduledExitQueue.Iterate(ctx, collections.NewPrefixedPairRange[int64, string](height))
	if err != nil {
		return fmt.Errorf("iterate scheduled exit queue: %w", err)
	}
	keys := make([]collections.Pair[int64, string], 0)
	for iterator.Valid() {
		key, err := iterator.Key()
		if err != nil {
			_ = iterator.Close()
			return fmt.Errorf("decode scheduled exit key: %w", err)
		}
		keys = append(keys, key)
		iterator.Next()
	}
	if err := iterator.Close(); err != nil {
		return fmt.Errorf("close scheduled exit iterator: %w", err)
	}

	for _, key := range keys {
		validator := key.K2()
		exit, err := k.ScheduledExits.Get(ctx, validator)
		if err != nil {
			return fmt.Errorf("read scheduled exit %s: %w", validator, err)
		}
		ownerBytes, err := k.addressCodec.StringToBytes(exit.Owner)
		if err != nil {
			return fmt.Errorf("decode scheduled exit owner: %w", err)
		}
		validatorBytes, err := k.stakingKeeper.ValidatorAddressCodec().StringToBytes(validator)
		if err != nil {
			return fmt.Errorf("decode scheduled exit validator: %w", err)
		}
		delegation, err := k.stakingKeeper.GetDelegation(ctx, sdk.AccAddress(ownerBytes), sdk.ValAddress(validatorBytes))
		if err != nil {
			if errors.Is(err, stakingtypes.ErrNoDelegation) {
				if err := k.removeScheduledExit(ctx, key, validator); err != nil {
					return err
				}
				emitTokenomicsEvent(ctx, "ortokenomics_exit_executed",
					sdk.NewAttribute("owner", exit.Owner),
					sdk.NewAttribute("validator", validator),
					sdk.NewAttribute("exit_height", fmt.Sprint(height)),
					sdk.NewAttribute("already_unbonded", "true"),
				)
				continue
			}
			return fmt.Errorf("read validator owner self-delegation: %w", err)
		}
		if delegation.Shares.IsPositive() {
			if _, _, err := k.stakingKeeper.Undelegate(ctx, sdk.AccAddress(ownerBytes), sdk.ValAddress(validatorBytes), delegation.Shares); err != nil {
				retryHeight, retryErr := k.retryScheduledExit(ctx, key, exit, height+1)
				if retryErr != nil {
					return retryErr
				}
				emitTokenomicsEvent(ctx, "ortokenomics_exit_retry_scheduled",
					sdk.NewAttribute("owner", exit.Owner),
					sdk.NewAttribute("validator", validator),
					sdk.NewAttribute("retry_height", fmt.Sprint(retryHeight)),
				)
				continue
			}
		}
		if err := k.removeScheduledExit(ctx, key, validator); err != nil {
			return err
		}
		emitTokenomicsEvent(ctx, "ortokenomics_exit_executed",
			sdk.NewAttribute("owner", exit.Owner),
			sdk.NewAttribute("validator", validator),
			sdk.NewAttribute("exit_height", fmt.Sprint(height)),
		)
	}
	return nil
}

// scheduledExitCountAtHeight 统计指定高度的已占用预约槽位。遍历上限固定为 100，
// 第 101 个键只用于确认容量已满，因此不会因全网预约数量增加而产生无界扫描。
func (k Keeper) scheduledExitCountAtHeight(ctx context.Context, height int64) (int, error) {
	iterator, err := k.ScheduledExitQueue.Iterate(ctx, collections.NewPrefixedPairRange[int64, string](height))
	if err != nil {
		return 0, fmt.Errorf("iterate scheduled exit capacity: %w", err)
	}
	defer iterator.Close()

	count := 0
	for iterator.Valid() && count < maxScheduledExitsPerHeight {
		count++
		iterator.Next()
	}
	return count, nil
}

// nextAvailableScheduledExitHeight 从给定高度开始寻找第一个有空位的高度。
// 每个 Validator 同时只能有一个预约，且 MaxValidators 当前为 1000，因此正常状态最多跨越十个满高度。
func (k Keeper) nextAvailableScheduledExitHeight(ctx context.Context, firstHeight int64) (int64, error) {
	for height := firstHeight; ; height++ {
		count, err := k.scheduledExitCountAtHeight(ctx, height)
		if err != nil {
			return 0, err
		}
		if count < maxScheduledExitsPerHeight {
			return height, nil
		}
		if height == int64(^uint64(0)>>1) {
			return 0, fmt.Errorf("scheduled exit retry height overflow")
		}
	}
}

// retryScheduledExit 原子移动队列索引和主记录，并返回实际写入的新高度供事件记录使用。
// 任一步存储写入失败都会让当前区块整体回滚，不会留下主记录与索引指向不同高度的半完成状态。
func (k Keeper) retryScheduledExit(ctx context.Context, oldKey collections.Pair[int64, string], exit types.ScheduledExit, firstHeight int64) (int64, error) {
	retryHeight, err := k.nextAvailableScheduledExitHeight(ctx, firstHeight)
	if err != nil {
		return 0, fmt.Errorf("find scheduled exit retry height: %w", err)
	}
	exit.ExitHeight = retryHeight
	if err := k.ScheduledExits.Set(ctx, exit.ValidatorAddress, exit); err != nil {
		return 0, fmt.Errorf("update scheduled exit retry height: %w", err)
	}
	if err := k.ScheduledExitQueue.Set(ctx, collections.Join(retryHeight, exit.ValidatorAddress)); err != nil {
		return 0, fmt.Errorf("index scheduled exit retry: %w", err)
	}
	if err := k.ScheduledExitQueue.Remove(ctx, oldKey); err != nil {
		return 0, fmt.Errorf("remove previous scheduled exit index: %w", err)
	}
	return retryHeight, nil
}

// removeScheduledExit 同时删除高度索引和 Validator 主记录；调用方依靠区块缓存保证原子性。
func (k Keeper) removeScheduledExit(ctx context.Context, key collections.Pair[int64, string], validator string) error {
	if err := k.ScheduledExitQueue.Remove(ctx, key); err != nil {
		return fmt.Errorf("remove executed exit index: %w", err)
	}
	if err := k.ScheduledExits.Remove(ctx, validator); err != nil {
		return fmt.Errorf("remove executed exit: %w", err)
	}
	return nil
}

// validateValidatorOwner 使用账户与 valoper 地址的底层20字节一致性确认 Owner 身份。
func (m msgServer) validateValidatorOwner(ownerValue, validatorValue string) (string, []byte, string, error) {
	owner, err := m.canonicalAccountAddress(ownerValue)
	if err != nil {
		return "", nil, "", sdkerrors.ErrInvalidAddress.Wrapf("invalid owner: %v", err)
	}
	ownerBytes, _ := m.addressCodec.StringToBytes(owner)
	validatorCodec := m.stakingKeeper.ValidatorAddressCodec()
	validatorBytes, err := validatorCodec.StringToBytes(validatorValue)
	if err != nil || len(validatorBytes) != 20 {
		return "", nil, "", sdkerrors.ErrInvalidAddress.Wrap("invalid validator address")
	}
	if !bytes.Equal(ownerBytes, validatorBytes) {
		return "", nil, "", sdkerrors.ErrUnauthorized.Wrap("signer is not validator owner")
	}
	validator, err := validatorCodec.BytesToString(validatorBytes)
	if err != nil {
		return "", nil, "", sdkerrors.ErrInvalidAddress.Wrapf("invalid validator address: %v", err)
	}
	return owner, validatorBytes, validator, nil
}
