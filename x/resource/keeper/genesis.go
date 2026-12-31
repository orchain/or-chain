package keeper

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/address"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/x/resource/types"
)

// ValidateGenesisState 使用应用实际地址 codec 完整校验 Resource 创世状态，但不执行任何状态写入。
// 该纯函数同时供 CLI ValidateGenesis 和 Keeper InitGenesis 调用，保证“预检查通过、启动时才因地址失败”的分叉不再发生。
func ValidateGenesisState(addressCodec address.Codec, genState types.GenesisState) error {
	if addressCodec == nil {
		return types.ErrInvalidRequest.Wrap("resource genesis address codec cannot be nil")
	}

	var maxResourceID uint64
	for _, resource := range genState.ResourceListings {
		if resource.ResourceId > maxResourceID {
			maxResourceID = resource.ResourceId
		}
	}
	var maxLeaseID uint64
	for _, lease := range genState.LeaseRecords {
		if lease.LeaseId > maxLeaseID {
			maxLeaseID = lease.LeaseId
		}
	}
	if err := validateNextID("next_resource_id", genState.NextResourceId, maxResourceID); err != nil {
		// 先由 Keeper 校验游标可保留 ErrOverflow 分类；protobuf 纯校验的字符串错误随后只处理普通字段问题。
		return err
	}
	if err := validateNextID("next_lease_id", genState.NextLeaseId, maxLeaseID); err != nil {
		return err
	}
	// 重置链发布要求两个 next_id 都由 Genesis 显式提供；
	// 直接校验原始状态，避免 CLI 预检把缺失序列悄悄修复后放行。
	if err := genState.Validate(); err != nil {
		return types.ErrInvalidRequest.Wrap(err.Error())
	}
	if _, err := canonicalAddress(addressCodec, "default_resource_operator", genState.Params.DefaultResourceOperator); err != nil {
		// Params.Validate 使用固定 origins codec；这里还需按应用实际 codec 校验并收敛到 EVM 20 字节非零账户域。
		return err
	}
	seenResources := make(map[uint64]struct{}, len(genState.ResourceListings))
	for _, resource := range genState.ResourceListings {
		if err := validateUniqueResourceID(seenResources, resource.ResourceId); err != nil {
			return err
		}
		if _, err := canonicalAddress(addressCodec, "resource owner", resource.Owner); err != nil {
			return err
		}
		if _, err := canonicalPayoutAddress(addressCodec, resource.PayoutAddress); err != nil {
			return err
		}
	}
	seenLeases := make(map[uint64]struct{}, len(genState.LeaseRecords))
	for _, lease := range genState.LeaseRecords {
		if err := validateUniqueLeaseID(seenLeases, lease.LeaseId); err != nil {
			return err
		}
		if _, err := canonicalAddress(addressCodec, "lease lessee", lease.Lessee); err != nil {
			return err
		}
		if _, err := canonicalPayoutAddress(addressCodec, lease.Payee); err != nil {
			return err
		}
		if lease.Operator != "" {
			if _, err := canonicalAddress(addressCodec, "lease operator", lease.Operator); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateGenesisState 使用当前 Keeper 配置的地址 codec 执行纯创世校验。
func (k Keeper) ValidateGenesisState(genState types.GenesisState) error {
	return ValidateGenesisState(k.addressCodec, genState)
}

// InitGenesis 根据传入的 genesis state 初始化模块状态。
func (k Keeper) InitGenesis(ctx context.Context, genState types.GenesisState) error {
	// Genesis 初始化不触发租赁状态机，只恢复资源和租赁记录本身；
	// 但任何写入前必须先经过与 CLI 完全相同的纯校验，阻止坏地址、缺失外键或容量超卖产生半截状态。
	if err := k.ValidateGenesisState(genState); err != nil {
		return err
	}
	normalizedParams := genState.Params
	var err error
	normalizedParams.DefaultResourceOperator, err = canonicalAddress(k.addressCodec, "default_resource_operator", genState.Params.DefaultResourceOperator)
	if err != nil {
		// Params.Validate 使用固定 origins codec；InitGenesis 还需用应用实际 codec 取得唯一文本，并在任何状态写入前失败。
		return err
	}

	normalizedResources := make([]types.ResourceListing, 0, len(genState.ResourceListings))
	for _, resource := range genState.ResourceListings {
		resource.Owner, err = canonicalAddress(k.addressCodec, "resource owner", resource.Owner)
		if err != nil {
			return err
		}
		resource.PayoutAddress, err = canonicalPayoutAddress(k.addressCodec, resource.PayoutAddress)
		if err != nil {
			return err
		}
		// Genesis 可接受合法的大写 Bech32 和展示字段首尾空白，但状态库只保存与 Msg 写路径一致的规范值，避免权限和筛选分裂。
		resource = normalizeResourceText(resource)
		normalizedResources = append(normalizedResources, resource)
	}

	normalizedLeases := make([]types.LeaseRecord, 0, len(genState.LeaseRecords))
	for _, lease := range genState.LeaseRecords {
		lease.Lessee, err = canonicalAddress(k.addressCodec, "lease lessee", lease.Lessee)
		if err != nil {
			return err
		}
		if lease.TotalPriceUor.Denom != "" {
			lease.Payee, err = canonicalPayoutAddress(k.addressCodec, lease.Payee)
			if err != nil {
				return err
			}
		}
		if lease.Operator != "" {
			lease.Operator, err = canonicalAddress(k.addressCodec, "lease operator", lease.Operator)
			if err != nil {
				return err
			}
		}
		// lessee 和历史 operator 同样统一文本表示；operator 是否等于当前默认值仍不作为历史导入条件。
		normalizedLeases = append(normalizedLeases, lease)
	}

	if err := k.Params.Set(ctx, normalizedParams); err != nil {
		return err
	}
	for _, resource := range normalizedResources {
		if err := k.SetResourceListing(ctx, resource); err != nil {
			return err
		}
	}
	if err := k.NextResourceID.Set(ctx, genState.NextResourceId); err != nil {
		return err
	}
	// Genesis 是完整快照，不需要分块迁移；先清空派生生命周期状态并标记 ready，
	// 后续 SetLeaseRecord 会在写每条租约时同步重建到期队列和资源占用计数。
	if err := k.LeaseExpiryQueue.Clear(ctx, nil); err != nil {
		return err
	}
	if err := k.LeaseActivationDeadlineQueue.Clear(ctx, nil); err != nil {
		return err
	}
	if err := k.ResourceOccupiedLeaseCount.Clear(ctx, nil); err != nil {
		return err
	}
	if err := k.LeaseLifecycleBackfillCursor.Remove(ctx); err != nil {
		return err
	}
	// Genesis 会完整重建到期队列；旧快照中的公平扫描位置没有意义，必须从最早到期项重新开始。
	if err := k.LeaseExpiryCursorEndAt.Remove(ctx); err != nil {
		return err
	}
	if err := k.LeaseExpiryCursorID.Remove(ctx); err != nil {
		return err
	}
	if err := k.LeaseActivationCursorDeadline.Remove(ctx); err != nil {
		return err
	}
	if err := k.LeaseActivationCursorID.Remove(ctx); err != nil {
		return err
	}
	if err := k.LeaseLifecycleIndexReady.Set(ctx, true); err != nil {
		return err
	}
	for _, lease := range normalizedLeases {
		if err := k.SetLeaseRecord(ctx, lease); err != nil {
			return err
		}
		if lease.TotalPriceUor.Denom != "" && lease.Status == types.LeaseStatusCreated {
			if err := k.LeaseActivationDeadlineQueue.Set(
				ctx,
				collections.Join(lease.ActivationDeadline, lease.LeaseId),
			); err != nil {
				return err
			}
		}
	}
	if err := k.NextLeaseID.Set(ctx, genState.NextLeaseId); err != nil {
		return err
	}
	liability := genState.EscrowLiabilityUor
	if liability.Denom == "" {
		// 只在 Proto 清理期间兼容旧测试 Genesis；v5 JSON 必须显式携带规范的 0uor 付款结果。
		liability = amount.ZeroUORCoin()
	}
	if err := k.EscrowLiabilityUor.Set(ctx, liability); err != nil {
		return err
	}
	return k.assertEscrowCovered(ctx)
}

// ExportGenesis 导出模块当前 genesis 状态。
func (k Keeper) ExportGenesis(ctx context.Context) (*types.GenesisState, error) {
	var err error

	genesis := &types.GenesisState{}
	genesis.Params, err = k.Params.Get(ctx)
	if err != nil {
		return nil, err
	}
	if err := genesis.Params.Validate(); err != nil {
		return nil, types.ErrInternal.Wrap(err.Error())
	}
	genesis.Params.DefaultResourceOperator, err = canonicalStoredAddress(k.addressCodec, "default_resource_operator", genesis.Params.DefaultResourceOperator)
	if err != nil {
		// 导出的参数会成为新链权限配置，存量合法大写表示统一输出为 canonical，坏地址则按内部状态损坏中止。
		return nil, err
	}

	err = k.ResourceListings.Walk(ctx, nil, func(id uint64, resource types.ResourceListing) (bool, error) {
		if resource.ResourceId != id {
			// ResourceListing 主键漂移会破坏资源和租赁的关联解释，导出 genesis 前必须拦截。
			return true, types.ErrInternal.Wrapf("resource_id mismatch: key %d value %d", id, resource.ResourceId)
		}
		if err := validateStoredResourceForRead(k.addressCodec, genesis.Params, resource); err != nil {
			// 导出资源会成为下一次 InitGenesis 的目录源数据，必须拒绝空 spec_summary、坏价格和坏状态。
			return true, err
		}
		resource.Owner, err = canonicalStoredAddress(k.addressCodec, "resource owner", resource.Owner)
		if err != nil {
			return true, err
		}
		payoutBytes, payoutErr := decodeStoredPayoutAddress(k.addressCodec, resource.PayoutAddress)
		if payoutErr != nil {
			return true, payoutErr
		}
		resource.PayoutAddress, err = k.addressCodec.BytesToString(payoutBytes)
		if err != nil || resource.PayoutAddress == "" {
			return true, types.ErrInternal.Wrap("invalid stored resource payout_address: cannot encode canonical address")
		}
		// 导出同时迁移旧 Genesis 留下的首尾空白，使新快照再次导入时不会传播多个等价 region/name 表示。
		resource = normalizeResourceText(resource)
		genesis.ResourceListings = append(genesis.ResourceListings, resource)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	err = k.LeaseRecords.Walk(ctx, nil, func(id uint64, lease types.LeaseRecord) (bool, error) {
		if lease.LeaseId != id {
			// LeaseRecord 主键漂移会让导出的租赁状态无法按原 lease_id 继续更新。
			return true, types.ErrInternal.Wrapf("lease_id mismatch: key %d value %d", id, lease.LeaseId)
		}
		if err := validateStoredLeaseFinancialSnapshot(
			k.addressCodec,
			genesis.Params,
			lease,
		); err != nil {
			// 导出应复用读侧完整租赁不变量，统一检查 lessee/operator 的 EVM 长度、状态机和租期；
			// 否则生成的快照可能通过 JSON 序列化，却无法由相同版本 InitGenesis 重新导入。
			return true, err
		}
		lease.Lessee, err = canonicalStoredAddress(k.addressCodec, "lease lessee", lease.Lessee)
		if err != nil {
			return true, err
		}
		if lease.Operator != "" {
			lease.Operator, err = canonicalStoredAddress(k.addressCodec, "lease operator", lease.Operator)
			if err != nil {
				return true, err
			}
		}
		lease.Payee, err = canonicalStoredAddress(k.addressCodec, "lease payee", lease.Payee)
		if err != nil {
			return true, err
		}
		genesis.LeaseRecords = append(genesis.LeaseRecords, lease)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	// 发号序列是完整快照的必需状态；缺失或坏值直接阻止导出，
	// 不再为旧链执行额外主表扫描或 max+1 推导。
	genesis.NextResourceId, err = k.NextResourceID.Get(ctx)
	if err != nil {
		return nil, err
	}
	genesis.NextLeaseId, err = k.NextLeaseID.Get(ctx)
	if err != nil {
		return nil, err
	}
	genesis.EscrowLiabilityUor, err = k.escrowLiability(ctx)
	if err != nil {
		return nil, err
	}
	expectedLiability := sdk.NewCoin(amount.BaseDenom, sdkmath.ZeroInt())
	for _, lease := range genesis.LeaseRecords {
		if lease.TotalPriceUor.Denom == "" || lease.Status != types.LeaseStatusCreated {
			continue
		}
		// 只有 created Lease 的全额预付款仍在模块账户；激活和取消都会一次性清空该笔托管负债。
		expectedLiability = sdk.NewCoin(
			amount.BaseDenom,
			expectedLiability.Amount.Add(lease.TotalPriceUor.Amount),
		)
	}
	if !expectedLiability.Equal(genesis.EscrowLiabilityUor) {
		return nil, types.ErrInternal.Wrapf(
			"stored escrow liability %s does not equal lease outstanding sum %s",
			genesis.EscrowLiabilityUor,
			expectedLiability,
		)
	}
	if err := k.assertEscrowCovered(ctx); err != nil {
		return nil, err
	}

	if err := genesis.Validate(); err != nil {
		// Resource 导出不仅要保证主键不漂移，还要保证资源容量、租赁外键和状态机字段可重放；
		// 否则导出的 genesis 会在下一次 InitGenesis 才失败，排查成本更高。
		return nil, types.ErrInternal.Wrap(err.Error())
	}

	return genesis, nil
}
