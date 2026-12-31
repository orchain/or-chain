package keeper

import (
	"context"

	"cosmossdk.io/collections"

	"orchain/x/run/types"
)

// InitGenesis 根据完整的全局授权、Run 和扣费流水快照初始化模块状态。
func (k Keeper) InitGenesis(ctx context.Context, genState types.GenesisState) error {
	// 本次协议会直接重置链，不接收缺少授权外键或旧托管字段的历史 Run。
	// 先完成全部纯校验和地址规范化，再写任何 KV，避免坏快照造成半截初始化。
	if err := genState.Validate(); err != nil {
		return types.ErrInvalidRequest.Wrap(err.Error())
	}

	normalized := genState
	var err error
	normalized.Params.DefaultRunOperator, err = canonicalAddress(
		k.addressCodec,
		"default_run_operator",
		normalized.Params.DefaultRunOperator,
	)
	if err != nil {
		return err
	}
	for index := range normalized.Authorizations {
		normalized.Authorizations[index].Owner, err = canonicalAddress(
			k.addressCodec,
			"authorization owner",
			normalized.Authorizations[index].Owner,
		)
		if err != nil {
			return err
		}
	}
	for index := range normalized.CurrentAuthorizations {
		normalized.CurrentAuthorizations[index].Owner, err = canonicalAddress(
			k.addressCodec,
			"current authorization owner",
			normalized.CurrentAuthorizations[index].Owner,
		)
		if err != nil {
			return err
		}
	}
	for index := range normalized.Runs {
		normalized.Runs[index].Creator, err = canonicalAddress(
			k.addressCodec,
			"run creator",
			normalized.Runs[index].Creator,
		)
		if err != nil {
			return err
		}
		normalized.Runs[index].Payee, err = canonicalAddress(
			k.addressCodec,
			"run payee",
			normalized.Runs[index].Payee,
		)
		if err != nil {
			return err
		}
		if normalized.Runs[index].Operator != "" {
			normalized.Runs[index].Operator, err = canonicalAddress(
				k.addressCodec,
				"run operator",
				normalized.Runs[index].Operator,
			)
			if err != nil {
				return err
			}
		}
	}
	if err := normalized.Validate(); err != nil {
		// 地址 canonical 化后再校验一次 owner/creator 外键，防止两个文本别名
		// 在规范化后意外合并为重复 current owner。
		return types.ErrInvalidRequest.Wrap(err.Error())
	}

	if err := k.Params.Set(ctx, normalized.Params); err != nil {
		return err
	}
	for _, authorization := range normalized.Authorizations {
		if err := k.Authorizations.Set(ctx, authorization.AuthorizationId, authorization); err != nil {
			return err
		}
	}
	for _, current := range normalized.CurrentAuthorizations {
		if err := k.CurrentAuthorizationByOwner.Set(ctx, current.Owner, current.AuthorizationId); err != nil {
			return err
		}
	}
	if err := k.NextAuthorizationID.Set(ctx, normalized.NextAuthorizationId); err != nil {
		return err
	}
	for _, run := range normalized.Runs {
		if err := k.SetRun(ctx, run); err != nil {
			return err
		}
	}
	if err := k.NextRunID.Set(ctx, normalized.NextRunId); err != nil {
		return err
	}
	for _, charge := range normalized.RunUsageCharges {
		chargeKey := collections.Join(charge.RunId, charge.UsageSequence)
		if err := k.RunUsageCharges.Set(ctx, chargeKey, charge); err != nil {
			return err
		}
		if err := k.AuthorizationChargeIndex.Set(
			ctx,
			collections.Join(charge.AuthorizationId, chargeKey),
		); err != nil {
			return err
		}
	}

	// Genesis 通过 SetRun 完整重建活动 Run 的超时索引，因此不需要旧链回填游标。
	// 过期队列由上面的 SetRun 从 Genesis 主记录确定性重建；游标属于派生进度，
	// 新链必须从队首开始，不能把任何旧扫描位置带入新状态。
	if err := k.RunExpiryCursorAt.Remove(ctx); err != nil {
		return err
	}
	return k.RunExpiryCursorID.Remove(ctx)
}

// ExportGenesis 导出可被同版本无损重新导入的完整模块快照。
func (k Keeper) ExportGenesis(ctx context.Context) (*types.GenesisState, error) {
	genesis := &types.GenesisState{}
	var err error

	genesis.Params, err = k.loadParamsForRead(ctx)
	if err != nil {
		return nil, err
	}
	genesis.Params.DefaultRunOperator, err = canonicalStoredAddress(
		k.addressCodec,
		"default_run_operator",
		genesis.Params.DefaultRunOperator,
	)
	if err != nil {
		return nil, err
	}

	err = k.Authorizations.Walk(ctx, nil, func(id uint64, authorization types.RunSpendAuthorization) (bool, error) {
		if authorization.AuthorizationId != id {
			return true, types.ErrInternal.Wrapf(
				"authorization_id mismatch: key %d value %d",
				id,
				authorization.AuthorizationId,
			)
		}
		authorization.Owner, err = canonicalStoredAddress(k.addressCodec, "authorization owner", authorization.Owner)
		if err != nil {
			return true, err
		}
		genesis.Authorizations = append(genesis.Authorizations, authorization)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	err = k.CurrentAuthorizationByOwner.Walk(ctx, nil, func(owner string, authorizationID uint64) (bool, error) {
		canonicalOwner, canonicalErr := canonicalStoredAddress(k.addressCodec, "current authorization owner", owner)
		if canonicalErr != nil {
			return true, canonicalErr
		}
		if canonicalOwner != owner {
			// owner 同时是主键；如果存量 key 不是 canonical，导出时悄悄改写
			// 会掩盖可能同时存在的别名键，必须按内部状态损坏中止。
			return true, types.ErrInternal.Wrapf("current authorization owner key is not canonical: %s", owner)
		}
		genesis.CurrentAuthorizations = append(genesis.CurrentAuthorizations, types.CurrentRunAuthorization{
			Owner:           owner,
			AuthorizationId: authorizationID,
		})
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	err = k.Runs.Walk(ctx, nil, func(id uint64, run types.Run) (bool, error) {
		if run.RunId != id {
			return true, types.ErrInternal.Wrapf("run_id mismatch: key %d value %d", id, run.RunId)
		}
		if err := validateStoredRunForRead(k.addressCodec, genesis.Params, run); err != nil {
			return true, err
		}
		run, err = canonicalizeStoredRunActors(k.addressCodec, run)
		if err != nil {
			return true, err
		}
		genesis.Runs = append(genesis.Runs, run)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	err = k.RunUsageCharges.Walk(
		ctx,
		nil,
		func(key collections.Pair[uint64, uint64], charge types.RunUsageCharge) (bool, error) {
			if charge.RunId != key.K1() || charge.UsageSequence != key.K2() {
				return true, types.ErrInternal.Wrapf(
					"charge key mismatch: key (%d,%d) value (%d,%d)",
					key.K1(),
					key.K2(),
					charge.RunId,
					charge.UsageSequence,
				)
			}
			genesis.RunUsageCharges = append(genesis.RunUsageCharges, charge)
			return false, nil
		},
	)
	if err != nil {
		return nil, err
	}

	// 本协议不兼容旧 Run，因此两个自增游标都必须真实存在；
	// 缺失时不能从主表猜测，否则会把损坏状态伪装成合法重置快照。
	genesis.NextRunId, err = k.NextRunID.Get(ctx)
	if err != nil {
		return nil, err
	}
	genesis.NextAuthorizationId, err = k.NextAuthorizationID.Get(ctx)
	if err != nil {
		return nil, err
	}

	if err := genesis.Validate(); err != nil {
		return nil, types.ErrInternal.Wrap(err.Error())
	}
	return genesis, nil
}
