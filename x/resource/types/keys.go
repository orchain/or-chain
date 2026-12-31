package types

import "cosmossdk.io/collections"

const (
	// ModuleName 定义模块名称。
	ModuleName = "resource"

	// StoreKey 定义模块主 store key。
	StoreKey = ModuleName

	// GovModuleName 复制 gov 模块名，用于避免直接依赖 x/gov。
	// 如果上游 gov 模块名发生变化，这里也应同步更新。
	// 参考：https://github.com/cosmos/cosmos-sdk/blob/v0.52.0-beta.2/x/gov/types/keys.go#L9
	GovModuleName = "gov"
)

// ParamsKey 是读取 Params 的状态前缀。
var ParamsKey = collections.NewPrefix("p_resource")

// ResourceListingsKey 是资源挂牌主表前缀，key 为 resource_id。
var ResourceListingsKey = collections.NewPrefix("resource_listings")

// LeaseRecordsKey 是租赁记录主表前缀，key 为 lease_id。
var LeaseRecordsKey = collections.NewPrefix("lease_records")

// NextResourceIDKey 保存下一条资源自增 ID。
var NextResourceIDKey = collections.NewPrefix("next_resource_id")

// NextLeaseIDKey 保存下一条租赁自增 ID。
var NextLeaseIDKey = collections.NewPrefix("next_lease_id")

// EscrowLiabilityUorKey 保存所有 created Lease 等待激活期间的聚合 uor 预付款负债。
// 激活直付或激活前退款都会整笔移除此负债，不再记录按时间逐步释放的收入。
var EscrowLiabilityUorKey = collections.NewPrefix("escrow_liability_uor")

// LeaseActivationDeadlineQueueKey 保存按 (activation_deadline, lease_id) 排序的 created 租约激活超时队列。
var LeaseActivationDeadlineQueueKey = collections.NewPrefix("lease_activation_deadline_queue")

// LeaseActivationCursorDeadlineKey 保存 BeginBlock 公平扫描激活超时队列时最后检查的截止时间。
var LeaseActivationCursorDeadlineKey = collections.NewPrefix("lease_activation_cursor_deadline")

// LeaseActivationCursorIDKey 保存 BeginBlock 公平扫描激活超时队列时最后检查的 lease_id。
var LeaseActivationCursorIDKey = collections.NewPrefix("lease_activation_cursor_id")

// LeaseExpiryQueueKey 保存按 (end_at, lease_id) 排序的 active 租约到期队列。
var LeaseExpiryQueueKey = collections.NewPrefix("lease_expiry_queue")

// ResourceOccupiedLeaseCountKey 保存每个资源当前 created/active 租约数量。
var ResourceOccupiedLeaseCountKey = collections.NewPrefix("resource_occupied_lease_count")

// LeaseLifecycleBackfillCursorKey 保存 v1 主表迁移到生命周期派生索引时最后完成的 lease_id。
var LeaseLifecycleBackfillCursorKey = collections.NewPrefix("lease_lifecycle_backfill_cursor")

// LeaseLifecycleIndexReadyKey 标记到期队列和资源占用计数已完整覆盖 LeaseRecords。
var LeaseLifecycleIndexReadyKey = collections.NewPrefix("lease_lifecycle_index_ready")

// LeaseExpiryCursorEndAtKey 保存 BeginBlock 公平扫描到期队列时最后检查的 end_at。
var LeaseExpiryCursorEndAtKey = collections.NewPrefix("lease_expiry_cursor_end_at")

// LeaseExpiryCursorIDKey 保存 BeginBlock 公平扫描到期队列时最后检查的 lease_id。
var LeaseExpiryCursorIDKey = collections.NewPrefix("lease_expiry_cursor_id")
