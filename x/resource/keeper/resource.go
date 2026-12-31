package keeper

import (
	"context"
	"errors"
	"math"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"

	"orchain/x/resource/types"
)

// GetResourceListing 按主键读取资源挂牌。
func (k Keeper) GetResourceListing(ctx context.Context, resourceID uint64) (types.ResourceListing, error) {
	resource, err := k.ResourceListings.Get(ctx, resourceID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.ResourceListing{}, types.ErrResourceNotFound.Wrapf("resource_id %d", resourceID)
	}
	if err != nil {
		// 资源记录坏字节属于链上状态错误，不能映射为 resource not found。
		return types.ResourceListing{}, err
	}
	if resource.ResourceId != resourceID {
		// ResourceListings 表 key 和 value.ResourceId 不一致会让租赁付款后刷新另一个资源主键；
		// 因此读取阶段必须先按内部状态错误中止。
		return types.ResourceListing{}, types.ErrInternal.Wrapf("resource_id mismatch: key %d value %d", resourceID, resource.ResourceId)
	}
	return resource, nil
}

// SetResourceListing 保存资源挂牌。
func (k Keeper) SetResourceListing(ctx context.Context, resource types.ResourceListing) error {
	return k.ResourceListings.Set(ctx, resource.ResourceId, resource)
}

// GetLeaseRecord 按主键读取租赁记录。
func (k Keeper) GetLeaseRecord(ctx context.Context, leaseID uint64) (types.LeaseRecord, error) {
	lease, err := k.LeaseRecords.Get(ctx, leaseID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.LeaseRecord{}, types.ErrLeaseNotFound.Wrapf("lease_id %d", leaseID)
	}
	if err != nil {
		// 租赁记录解码失败应暴露原始错误，避免 operator 误以为只是传错 lease_id。
		return types.LeaseRecord{}, err
	}
	if lease.LeaseId != leaseID {
		// LeaseRecords 表 key 和 value.LeaseId 不一致会导致状态回写迁移到另一个租赁主键。
		return types.LeaseRecord{}, types.ErrInternal.Wrapf("lease_id mismatch: key %d value %d", leaseID, lease.LeaseId)
	}
	return lease, nil
}

// SetLeaseRecord 保存租赁记录。
func (k Keeper) SetLeaseRecord(ctx context.Context, lease types.LeaseRecord) error {
	// 所有正常写入口都必须经过这里，同一事务内同步主表、到期队列和容量计数，避免 BeginBlock 读取到半更新索引。
	return k.setLeaseRecordWithLifecycleIndexes(ctx, lease)
}

func (k Keeper) occupiedLeaseCount(ctx context.Context, _ types.Params, resourceID uint64) (uint64, error) {
	indexReady, err := k.leaseLifecycleIndexIsReady(ctx)
	if err != nil {
		return 0, err
	}
	if !indexReady {
		// 回填期间的派生计数只是 LeaseRecords 的前缀子集，不能作为收款、缩容或释放容量的依据；
		// 这里返回可重试错误，使每笔交易/查询保持 O(1)，而不是在升级窗口退化为无界全表扫描。
		return 0, types.ErrInvalidState.Wrap("lease lifecycle index is rebuilding")
	}
	// v2 派生计数完整后使用 O(1) 读取，自动到期处理每条租约也不会再次扫描主表。
	return k.resourceOccupiedCount(ctx, resourceID)
}

func (k Keeper) refreshResourceCapacityStatus(ctx context.Context, params types.Params, resourceID uint64) error {
	resource, err := k.GetResourceListing(ctx, resourceID)
	if err != nil {
		return err
	}
	if resource.Status == types.ResourceStatusDisabled {
		// disabled 是 owner 的主动停用状态，租赁释放不能自动把停用资源重新上架。
		return nil
	}
	occupied, err := k.occupiedLeaseCount(ctx, params, resourceID)
	if err != nil {
		return err
	}
	if occupied >= uint64(resource.CapacitySlots) {
		resource.Status = types.ResourceStatusLeased
	} else {
		resource.Status = types.ResourceStatusAvailable
	}
	// 容量释放会改变资源可租赁状态，updated_at 也要跟随本次状态交易推进，便于索引器按时间同步资源列表。
	resource.UpdatedAt = sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
	return k.SetResourceListing(ctx, resource)
}

func (k Keeper) ensureResourceCapacityRefreshable(ctx context.Context, params types.Params, resourceID uint64) error {
	if _, err := k.GetResourceListing(ctx, resourceID); err != nil {
		return err
	}
	// 这里只做只读遍历，提前暴露租赁集合解码错误；真正的状态刷新仍由 refreshResourceCapacityStatus 执行。
	_, err := k.occupiedLeaseCount(ctx, params, resourceID)
	return err
}

func leaseOccupiesCapacity(status string) bool {
	return status == types.LeaseStatusCreated || status == types.LeaseStatusActive
}

func (k Keeper) validateStoredResourceInventoryForRead(ctx context.Context, params types.Params, resource types.ResourceListing) error {
	if err := validateStoredResourceForRead(k.addressCodec, params, resource); err != nil {
		return err
	}
	occupied, err := k.occupiedLeaseCount(ctx, params, resource.ResourceId)
	if err != nil {
		return err
	}
	if occupied > uint64(resource.CapacitySlots) {
		// Resource.capacity_slots 是租赁容量上限；占用数超过容量说明旧状态绕过了 CreateLease/UpdateResource 保护。
		return types.ErrInternal.Wrapf("resource %d occupied leases exceed capacity_slots", resource.ResourceId)
	}
	if resource.Status == types.ResourceStatusAvailable && occupied >= uint64(resource.CapacitySlots) {
		// 运行时最后一个槽位被占用时会自动把资源标为 leased；
		// full 但 available 的资源会误导前端继续发起租赁，因此读侧和付款前都必须拒绝。
		return types.ErrInternal.Wrapf("resource %d is full but status is available", resource.ResourceId)
	}
	if resource.Status == types.ResourceStatusLeased && occupied < uint64(resource.CapacitySlots) {
		// leased 表示容量已满，不是普通暂停开关；未满却 leased 会永久阻断剩余容量。
		return types.ErrInternal.Wrapf("resource %d is not full but status is leased", resource.ResourceId)
	}
	return nil
}

func (k Keeper) validateStoredLeaseForRead(ctx context.Context, params types.Params, lease types.LeaseRecord) error {
	resource, err := k.GetResourceListing(ctx, lease.ResourceId)
	if err != nil {
		if types.ErrResourceNotFound.Is(err) {
			// 先验证外键，使孤儿租约明确报告缺失资源，而不是被后续财务字段错误掩盖。
			return types.ErrInternal.Wrapf("lease %d references missing resource %d", lease.LeaseId, lease.ResourceId)
		}
		return err
	}
	if err := validateStoredLeaseFinancialSnapshot(
		k.addressCodec,
		params,
		lease,
	); err != nil {
		return err
	}
	return validateStoredResourceForRead(k.addressCodec, params, resource)
}

func (k Keeper) loadParamsForRead(ctx context.Context) (types.Params, error) {
	params, err := k.Params.Get(ctx)
	if err != nil {
		if !errors.Is(err, collections.ErrNotFound) {
			return types.Params{}, types.ErrInternal.Wrapf("failed to load params: %v", err)
		}
		// 查询路径兼容旧状态缺少 Params 的场景，使用默认参数继续校验可读记录。
		params = types.DefaultParams()
	}
	if err := params.Validate(); err != nil {
		return types.Params{}, types.ErrInternal.Wrap(err.Error())
	}
	return params, nil
}

func (k Keeper) nextResourceID(ctx context.Context) (uint64, error) {
	id, err := k.nextResourceIDCandidate(ctx)
	if err != nil {
		return 0, err
	}
	if err := k.NextResourceID.Set(ctx, id+1); err != nil {
		return 0, err
	}
	return id, nil
}

func (k Keeper) nextResourceIDCandidate(ctx context.Context) (uint64, error) {
	// 自增 ID 从 1 开始，方便前端和 EVM precompile 使用正整数引用真实资源。
	id, err := k.NextResourceID.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		// next_resource_id 是新 Genesis 的必需状态；缺失时直接拒绝挂牌，
		// 不能让每个 Worker 的交易为了旧状态兼容而扫描全部资源主表。
		return 0, types.ErrInternal.Wrap("next_resource_id is not initialized")
	}
	if err != nil {
		// next_resource_id 坏值不能按未初始化处理，否则资源挂牌会重复使用旧主键。
		return 0, err
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_resource_id must be positive")
	}
	if id == math.MaxUint64 {
		// Resource ID 不能从 uint64 上限回绕为 0，0 在所有业务校验中都表示非法主键。
		return 0, types.ErrOverflow.Wrap("next_resource_id overflow")
	}
	occupied, err := k.ResourceListings.Has(ctx, id)
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to check next_resource_id %d: %v", id, err)
	}
	if occupied {
		// 候选资源键已存在时必须在写入前失败；精确 Has 检查即可保护历史挂牌，
		// 不需要把正常创建退化为对 ResourceListings 的全表遍历。
		return 0, types.ErrInternal.Wrapf("next_resource_id %d already exists", id)
	}
	return id, nil
}

func (k Keeper) nextLeaseIDCandidate(ctx context.Context) (uint64, error) {
	id, err := k.NextLeaseID.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		// next_lease_id 缺失表示链状态未由合法 Genesis 初始化；
		// 必须在付款前失败，不能扫描 LeaseRecords 后继续收取用户 OR。
		return 0, types.ErrInternal.Wrap("next_lease_id is not initialized")
	}
	if err != nil {
		// next_lease_id 解码失败时拒绝创建租赁，避免租赁账本主键不可信。
		return 0, err
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_lease_id must be positive")
	}
	if id == math.MaxUint64 {
		// Lease ID 到顶后继续递增会污染 next_lease_id，因此创建前必须显式失败。
		return 0, types.ErrOverflow.Wrap("next_lease_id overflow")
	}
	occupied, err := k.LeaseRecords.Has(ctx, id)
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to check next_lease_id %d: %v", id, err)
	}
	if occupied {
		// 付款前只检查候选 Lease 主键是否占用，就能阻止历史租约覆盖；
		// 该检查的 KV 次数固定，不随租约总量增长。
		return 0, types.ErrInternal.Wrapf("next_lease_id %d already exists", id)
	}
	return id, nil
}

func (k Keeper) paginateResources(ctx context.Context, req *types.QueryResourcesRequest) ([]types.ResourceListing, *query.PageResponse, error) {
	// 链状态没有 owner/region 二级索引，因此在一次确定性的主键遍历中先执行谓词，再按命中集合分页。
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	filter, err := k.newResourceListFilter(params, req)
	if err != nil {
		return nil, nil, err
	}
	return collectionFilteredPaginate(ctx, k.ResourceListings, req.Pagination, filter.predicate(k), func(_ uint64, resource types.ResourceListing) (types.ResourceListing, error) {
		if err := k.validateStoredResourceInventoryForRead(ctx, params, resource); err != nil {
			return types.ResourceListing{}, err
		}
		// 列表和详情必须输出同一规范文本，避免前端因读取入口不同看到两个 region/name 表示。
		return normalizeResourceText(resource), nil
	})
}

func (k Keeper) paginateLeases(ctx context.Context, req *types.QueryLeasesRequest) ([]types.LeaseRecord, *query.PageResponse, error) {
	// 租赁筛选包含关联资源 owner，必须在 Keeper 遍历中解析外键后再推进分页计数，不能在返回当前页后补过滤。
	params, err := k.loadParamsForRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	filter, err := k.newLeaseListFilter(req)
	if err != nil {
		return nil, nil, err
	}
	return collectionFilteredPaginate(ctx, k.LeaseRecords, req.Pagination, filter.predicate(ctx, k), func(_ uint64, lease types.LeaseRecord) (types.LeaseRecord, error) {
		if err := k.validateStoredLeaseForRead(ctx, params, lease); err != nil {
			return types.LeaseRecord{}, err
		}
		return lease, nil
	})
}
