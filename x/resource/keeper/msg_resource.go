package keeper

import (
	"context"
	"strconv"
	"strings"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/internal/platform"
	"orchain/x/resource/types"
)

const (
	eventTypeResourceRegistered = "resource_registered"
	eventTypeResourceUpdated    = "resource_updated"
	eventTypeLeaseCreated       = "lease_created"

	attributeKeyCreator            = "creator"
	attributeKeyOwner              = "owner"
	attributeKeyOperator           = "operator"
	attributeKeyResourceID         = "resource_id"
	attributeKeyLeaseID            = "lease_id"
	attributeKeyStatus             = "status"
	attributeKeyPayee              = "payee"
	attributeKeyBillingPeriod      = "billing_period"
	attributeKeyPeriodCount        = "period_count"
	attributeKeyTotalPriceUOR      = "total_price_uor"
	attributeKeyActivationDeadline = "activation_deadline"
)

// RegisterResource 是默认 Resource Operator 发布官方可租赁资源的原生入口。
// 资源价格使用 sdk.Coin 保存，避免 18 位 OR 金额被 uint64 上限截断或被字符串解析分支误解释。
func (m msgServer) RegisterResource(ctx context.Context, msg *types.MsgRegisterResource) (*types.MsgRegisterResourceResponse, error) {
	if msg == nil {
		// nil 资源挂牌请求是调用方错误，应在读取 Params 前拒绝，避免被链状态异常误分类。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// 复制后规范化 creator，既不修改调用方消息，又保证 owner、事件和 EVM caller 使用同一文本表示。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	canonicalOperator, err := canonicalStoredAddress(m.addressCodec, "default_resource_operator", params.DefaultResourceOperator)
	if err != nil {
		return nil, err
	}
	if msg.Creator != canonicalOperator {
		// Resource 不是开放卖家市场；只有治理参数指定的官方 Operator 可以创建挂牌。
		// 权限必须在分配自增 ID 和写状态之前完成，普通钱包即使直接调用 Msg 或 precompile 也不能消耗目录主键。
		return nil, types.ErrUnauthorized.Wrapf(
			"creator %s is not default resource operator",
			msg.Creator,
		)
	}
	normalizedMsg.PayoutAddress, err = canonicalPayoutAddress(m.addressCodec, msg.PayoutAddress)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateResourceFields(
		params,
		msg.Name,
		msg.Region,
		msg.SpecSummary,
		msg.MonthlyPriceUor,
		msg.YearlyPriceUor,
		msg.CapacitySlots,
	); err != nil {
		return nil, err
	}

	id, err := m.nextResourceID(ctx)
	if err != nil {
		return nil, err
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	// owner 固定来自 creator，避免调用方传入任意 owner 挂牌。
	resource := types.ResourceListing{
		ResourceId: id,
		Owner:      msg.Creator,
		// owner 保留官方 Operator 管理权，payout_address 仅定义新 Lease 的实际收款钱包，两种权限不得混用。
		PayoutAddress:   msg.PayoutAddress,
		Name:            strings.TrimSpace(msg.Name),
		Region:          strings.TrimSpace(msg.Region),
		SpecSummary:     strings.TrimSpace(msg.SpecSummary),
		MonthlyPriceUor: msg.MonthlyPriceUor,
		YearlyPriceUor:  msg.YearlyPriceUor,
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   msg.CapacitySlots,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := m.SetResourceListing(ctx, resource); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeResourceRegistered,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyOwner, resource.Owner),
			sdk.NewAttribute(attributeKeyResourceID, strconv.FormatUint(id, 10)),
			sdk.NewAttribute(attributeKeyStatus, resource.Status),
		),
	)
	return &types.MsgRegisterResourceResponse{ResourceId: id}, nil
}

func (m msgServer) UpdateResource(ctx context.Context, msg *types.MsgUpdateResource) (*types.MsgUpdateResourceResponse, error) {
	if msg == nil {
		// nil 更新消息无需依赖 Params 即可判定无效，先返回请求错误保持错误分类稳定。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}

	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	// 更新权限按账户 bytes 语义判断；先把消息 creator 变成 canonical 文本，避免大小写 Bech32 被误判成不同 owner。
	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	canonicalOperator, err := canonicalStoredAddress(m.addressCodec, "default_resource_operator", params.DefaultResourceOperator)
	if err != nil {
		return nil, err
	}
	if msg.Creator != canonicalOperator {
		// 更新入口与注册入口使用同一个链上 Operator 权限源，不能仅依赖历史 owner 或前端是否展示按钮。
		return nil, types.ErrUnauthorized.Wrapf(
			"creator %s is not default resource operator",
			msg.Creator,
		)
	}
	normalizedMsg.PayoutAddress, err = canonicalPayoutAddress(m.addressCodec, msg.PayoutAddress)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if err := validateResourceFields(
		params,
		msg.Name,
		msg.Region,
		msg.SpecSummary,
		msg.MonthlyPriceUor,
		msg.YearlyPriceUor,
		msg.CapacitySlots,
	); err != nil {
		return nil, err
	}
	if err := validateResourceStatus(msg.Status); err != nil {
		return nil, err
	}
	if msg.ResourceId == 0 {
		// 资源主键由 RegisterResource 从 1 开始分配，0 是调用方入参错误，
		// 在访问状态库前返回 invalid request，避免误导成链上资源不存在。
		return nil, types.ErrInvalidRequest.Wrap("resource_id must be positive")
	}

	resource, err := m.GetResourceListing(ctx, msg.ResourceId)
	if err != nil {
		return nil, err
	}
	canonicalOwner, err := canonicalStoredAddress(m.addressCodec, "resource owner", resource.Owner)
	if err != nil {
		return nil, err
	}
	if canonicalOwner != msg.Creator {
		return nil, types.ErrUnauthorized.Wrapf("creator %s is not resource owner", msg.Creator)
	}
	occupiedSlots, err := m.occupiedLeaseCount(ctx, params, msg.ResourceId)
	if err != nil {
		return nil, err
	}
	if occupiedSlots > uint64(msg.CapacitySlots) {
		return nil, types.ErrInvalidRequest.Wrap("capacity_slots cannot be lower than occupied lease slots")
	}
	if msg.Status == types.ResourceStatusLeased && occupiedSlots < uint64(msg.CapacitySlots) {
		// leased 是资源容量已满的派生状态，不是 owner 的手动暂停开关；
		// 未满资源若被写成 leased，会在创建租赁入口被当作不可用资源并永久阻断剩余容量。
		return nil, types.ErrInvalidRequest.Wrap("leased status requires full resource capacity")
	}
	// 更新历史资源时顺带把合法的大写 owner 迁移为 canonical 文本，不改变底层账户和资源所有权。
	resource.Owner = canonicalOwner
	// 更新资源只允许 owner 修改展示字段、价格、状态和容量，不改变资源主键。
	resource.Name = strings.TrimSpace(msg.Name)
	resource.Region = strings.TrimSpace(msg.Region)
	resource.SpecSummary = strings.TrimSpace(msg.SpecSummary)
	resource.MonthlyPriceUor = msg.MonthlyPriceUor
	resource.YearlyPriceUor = msg.YearlyPriceUor
	// 更新只改变未来 Lease 的收款快照；历史 Lease.payee 已经固化，不需要也禁止遍历改写。
	resource.PayoutAddress = msg.PayoutAddress
	resource.Status = msg.Status
	resource.CapacitySlots = msg.CapacitySlots
	if resource.Status != types.ResourceStatusDisabled && occupiedSlots >= uint64(resource.CapacitySlots) {
		// leased 是容量派生状态；资源已满载时不能被 owner 手动标回 available，
		// 否则查询层会展示“可租赁”但创建入口又会因容量满而拒绝。
		resource.Status = types.ResourceStatusLeased
	}
	resource.UpdatedAt = sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	if err := m.SetResourceListing(ctx, resource); err != nil {
		return nil, err
	}
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeResourceUpdated,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyResourceID, strconv.FormatUint(resource.ResourceId, 10)),
			sdk.NewAttribute(attributeKeyStatus, resource.Status),
		),
	)
	return &types.MsgUpdateResourceResponse{}, nil
}

func (m msgServer) CreateLease(ctx context.Context, msg *types.MsgCreateLease) (*types.MsgCreateLeaseResponse, error) {
	if msg == nil {
		// nil 租赁请求是请求体错误，必须在读取 Params、资源和银行余额前中止。
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	// v5 只有固定包月/包年托管入口；开始和结束时间完全由激活区块及套餐周期推导。
	return m.createEscrowLease(ctx, msg)
}

// createEscrowLease 创建固定包月/包年租约，并把全额预付款暂存在 Resource 模块账户。
// created 阶段只有两条资金出口：激活时全额付给固化 payee，或激活前取消/失败/超时全额退给 lessee。
func (m msgServer) createEscrowLease(ctx context.Context, msg *types.MsgCreateLease) (*types.MsgCreateLeaseResponse, error) {
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}

	normalizedMsg := *msg
	normalizedMsg.Creator, err = canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	normalizedMsg.Lessee, err = canonicalAddress(m.addressCodec, "lessee", msg.Lessee)
	if err != nil {
		return nil, err
	}
	msg = &normalizedMsg
	if msg.Creator != msg.Lessee {
		return nil, types.ErrUnauthorized.Wrap("creator must equal lessee")
	}
	if platform.IsConfiguredExecutorAddress(msg.Creator, params.DefaultResourceOperator) {
		return nil, types.ErrUnauthorized.Wrap("platform executor cannot create lease")
	}
	if msg.ResourceId == 0 {
		return nil, types.ErrInvalidRequest.Wrap("resource_id must be positive")
	}

	resource, err := m.GetResourceListing(ctx, msg.ResourceId)
	if err != nil {
		return nil, err
	}
	if err := m.validateStoredResourceInventoryForRead(ctx, params, resource); err != nil {
		return nil, err
	}
	if resource.Status != types.ResourceStatusAvailable {
		return nil, types.ErrInvalidState.Wrap("resource must be available")
	}
	occupiedSlots, err := m.occupiedLeaseCount(ctx, params, msg.ResourceId)
	if err != nil {
		return nil, err
	}
	if occupiedSlots >= uint64(resource.CapacitySlots) {
		return nil, types.ErrInvalidState.Wrap("resource capacity is full")
	}

	unitPrice, totalPrice, termSeconds, err := types.CalculateLeasePackage(
		resource,
		params,
		msg.BillingPeriod,
		msg.PeriodCount,
	)
	if err != nil {
		return nil, err
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	activationDeadline, err := types.CalculateActivationDeadline(now, params.ActivationTimeoutSeconds)
	if err != nil {
		return nil, err
	}

	lesseeBytes, err := m.addressCodec.StringToBytes(msg.Lessee)
	if err != nil {
		return nil, types.ErrInvalidRequest.Wrapf("invalid lessee: %v", err)
	}
	canonicalPayee, err := canonicalPayoutAddress(m.addressCodec, resource.PayoutAddress)
	if err != nil {
		// Resource 已通过写入口验证；这里失败代表存量状态损坏，而不是租赁用户的请求错误。
		return nil, types.ErrInternal.Wrapf("invalid stored resource payout_address: %v", err)
	}
	if m.bankKeeper == nil {
		return nil, types.ErrInternal.Wrap("bank keeper is not configured")
	}
	id, err := m.nextLeaseIDCandidate(ctx)
	if err != nil {
		return nil, err
	}

	lease := types.LeaseRecord{
		LeaseId:            id,
		ResourceId:         msg.ResourceId,
		Lessee:             msg.Lessee,
		Status:             types.LeaseStatusCreated,
		StartAt:            0,
		EndAt:              0,
		CreatedAt:          now,
		UpdatedAt:          now,
		Payee:              canonicalPayee,
		BillingPeriod:      msg.BillingPeriod,
		PeriodCount:        msg.PeriodCount,
		UnitPriceUor:       unitPrice,
		TotalPriceUor:      totalPrice,
		PaidOutUor:         amount.ZeroUORCoin(),
		RefundedUor:        amount.ZeroUORCoin(),
		TermSeconds:        termSeconds,
		ActivationDeadline: activationDeadline,
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return nil, err
	}
	leaseCoins := sdk.NewCoins(totalPrice)
	if !m.bankKeeper.SpendableCoins(ctx, sdk.AccAddress(lesseeBytes)).IsAllGTE(leaseCoins) {
		return nil, types.ErrInsufficientBalance.Wrapf(
			"lessee %s has insufficient %s",
			msg.Lessee,
			amount.BaseDenom,
		)
	}

	// 从这里开始的 Bank 与 KV 写入由 Cosmos SDK 交易缓存保证原子回滚；
	// 任一后续索引、容量、负债覆盖检查失败都不会留下半完成托管。
	if err := m.bankKeeper.SendCoinsFromAccountToModule(
		ctx,
		sdk.AccAddress(lesseeBytes),
		types.ModuleName,
		leaseCoins,
	); err != nil {
		return nil, types.ErrInsufficientBalance.Wrapf("failed to escrow lease price: %v", err)
	}
	if err := m.addEscrowLiability(ctx, totalPrice); err != nil {
		return nil, err
	}
	if err := m.SetLeaseRecord(ctx, lease); err != nil {
		return nil, err
	}
	if err := m.LeaseActivationDeadlineQueue.Set(
		ctx,
		collections.Join(lease.ActivationDeadline, lease.LeaseId),
	); err != nil {
		return nil, types.ErrInternal.Wrapf("failed to index lease activation deadline: %v", err)
	}
	if err := m.NextLeaseID.Set(ctx, id+1); err != nil {
		return nil, types.ErrInternal.Wrapf("failed to advance next_lease_id: %v", err)
	}
	if occupiedSlots+1 >= uint64(resource.CapacitySlots) {
		resource.Status = types.ResourceStatusLeased
		resource.UpdatedAt = now
		if err := m.SetResourceListing(ctx, resource); err != nil {
			return nil, err
		}
	}
	if err := m.assertEscrowCovered(ctx); err != nil {
		return nil, err
	}

	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(
		sdk.NewEvent(
			eventTypeLeaseCreated,
			sdk.NewAttribute(attributeKeyCreator, msg.Creator),
			sdk.NewAttribute(attributeKeyResourceID, strconv.FormatUint(msg.ResourceId, 10)),
			sdk.NewAttribute(attributeKeyLeaseID, strconv.FormatUint(id, 10)),
			sdk.NewAttribute(attributeKeyStatus, lease.Status),
			sdk.NewAttribute(attributeKeyPayee, lease.Payee),
			sdk.NewAttribute(attributeKeyBillingPeriod, lease.BillingPeriod),
			sdk.NewAttribute(attributeKeyPeriodCount, strconv.FormatUint(uint64(lease.PeriodCount), 10)),
			sdk.NewAttribute(attributeKeyTotalPriceUOR, lease.TotalPriceUor.String()),
			sdk.NewAttribute(attributeKeyActivationDeadline, strconv.FormatInt(lease.ActivationDeadline, 10)),
		),
	)
	return &types.MsgCreateLeaseResponse{LeaseId: id}, nil
}

func (m msgServer) loadParams(ctx context.Context) (types.Params, error) {
	params, err := m.Params.Get(ctx)
	if err != nil {
		// Resource Params 控制挂牌、租赁和默认 operator；读不到说明链状态异常，不能继续执行写交易。
		return types.Params{}, types.ErrInternal.Wrapf("failed to load params: %v", err)
	}
	if err := params.Validate(); err != nil {
		// 非法存量 Params 会破坏资源状态机，必须按内部状态错误拒绝，避免误导为调用方字段问题。
		return types.Params{}, types.ErrInternal.Wrap(err.Error())
	}
	return params, nil
}
