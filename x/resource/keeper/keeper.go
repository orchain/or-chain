package keeper

import (
	"bytes"
	"fmt"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/address"
	corestore "cosmossdk.io/core/store"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"orchain/x/resource/types"
)

type Keeper struct {
	storeService corestore.KVStoreService
	cdc          codec.Codec
	addressCodec address.Codec
	bankKeeper   types.BankKeeper
	// addressCodec 统一校验 owner、lessee、operator，保证原生交易和 EVM 地址映射一致。
	// authority 保留模块装配配置；参数交易的实际权限统一由当前链上 Admin 决定。
	authority []byte
	// adminKeeper 每次读取链上当前 Admin，避免把初始钱包固化在构造配置中。
	adminKeeper types.AdminKeeper

	Schema collections.Schema
	Params collections.Item[types.Params]
	// ResourceListings 保存所有资源挂牌主记录。
	ResourceListings collections.Map[uint64, types.ResourceListing]
	// LeaseRecords 保存所有资源租赁主记录。
	LeaseRecords collections.Map[uint64, types.LeaseRecord]
	// NextResourceID 保存下一条资源自增 ID。
	NextResourceID collections.Item[uint64]
	// NextLeaseID 保存下一条租赁自增 ID。
	NextLeaseID collections.Item[uint64]
	// EscrowLiabilityUor 只保存所有 created Lease 仍留在 Resource 模块账户中的预付款总额。
	// 激活会全额付款，激活前取消会全额退款，因此 active/expired/cancelled 都不再形成托管负债。
	EscrowLiabilityUor collections.Item[sdk.Coin]
	// LeaseActivationDeadlineQueue 只索引 created 租约，按激活截止时间和 lease_id 稳定排序。
	LeaseActivationDeadlineQueue collections.KeySet[collections.Pair[int64, uint64]]
	// LeaseActivationCursorDeadline 与 LeaseActivationCursorID 组成激活超时队列的公平扫描游标。
	LeaseActivationCursorDeadline collections.Item[int64]
	LeaseActivationCursorID       collections.Item[uint64]
	// LeaseExpiryQueue 只索引 active 租约，Pair 第一项为 end_at、第二项为 lease_id，保证到期顺序稳定。
	LeaseExpiryQueue collections.KeySet[collections.Pair[int64, uint64]]
	// ResourceOccupiedLeaseCount 是 created/active 租约数量的派生计数，避免 BeginBlock 为释放容量扫描全租约表。
	ResourceOccupiedLeaseCount collections.Map[uint64, uint64]
	// LeaseLifecycleBackfillCursor 让旧 v1 状态按固定批次重建派生索引，节点重启后可从上次位置继续。
	LeaseLifecycleBackfillCursor collections.Item[uint64]
	// LeaseLifecycleIndexReady 为 true 后，容量查询可安全使用 O(1) 派生计数。
	LeaseLifecycleIndexReady collections.Item[bool]
	// LeaseExpiryCursorEndAt 与 LeaseExpiryCursorID 共同组成到期队列复合游标；
	// 某条坏租约流转失败时，下一区块仍会从它之后继续，避免健康租约被永久头部阻塞。
	LeaseExpiryCursorEndAt collections.Item[int64]
	LeaseExpiryCursorID    collections.Item[uint64]
}

func NewKeeper(
	storeService corestore.KVStoreService,
	cdc codec.Codec,
	addressCodec address.Codec,
	authority []byte,
	bankKeeper types.BankKeeper,
	adminKeeper types.AdminKeeper,

) Keeper {
	// 构造期校验 authority 能让配置错误在节点启动时立刻暴露。
	// Bech32 codec 对空 bytes 可能返回空字符串且不报错，必须在编码校验前单独拒绝空治理主体。
	if len(authority) == 0 {
		panic("invalid authority address: cannot be empty")
	}
	if len(authority) != common.AddressLength {
		// Resource 治理交易也可经 EVM 预编译进入，authority 必须与 msg.sender 使用同一 20 字节账户域；
		// 单纯调用 Bech32 codec 无法拦截 19/21 字节负载，必须在 Keeper 构造期精确校验。
		panic(fmt.Sprintf("invalid authority address: must be %d bytes", common.AddressLength))
	}
	if bytes.Equal(authority, make([]byte, len(authority))) {
		// 全零字节能够被 Bech32 codec 正常编码，但没有对应签名者；
		// 允许它成为 authority 会永久关闭治理参数修复入口，因此必须在节点启动期立即失败。
		panic("invalid authority address: zero address is not allowed")
	}
	if _, err := addressCodec.BytesToString(authority); err != nil {
		panic(fmt.Sprintf("invalid authority address %s: %s", authority, err))
	}

	// 缺少权限源必须在装配时失败，不能退回无法使用的 gov 权限或默认放行。
	if adminKeeper == nil {
		panic("admin keeper cannot be nil")
	}

	sb := collections.NewSchemaBuilder(storeService)

	k := Keeper{
		storeService: storeService,
		cdc:          cdc,
		addressCodec: addressCodec,
		bankKeeper:   bankKeeper,
		authority:    authority,
		adminKeeper:  adminKeeper,

		Params: collections.NewItem(sb, types.ParamsKey, "params", codec.CollValue[types.Params](cdc)),
		ResourceListings: collections.NewMap(
			sb,
			types.ResourceListingsKey,
			"resource_listings",
			collections.Uint64Key,
			codec.CollValue[types.ResourceListing](cdc),
		),
		LeaseRecords: collections.NewMap(
			sb,
			types.LeaseRecordsKey,
			"lease_records",
			collections.Uint64Key,
			codec.CollValue[types.LeaseRecord](cdc),
		),
		NextResourceID: collections.NewItem(sb, types.NextResourceIDKey, "next_resource_id", collections.Uint64Value),
		NextLeaseID:    collections.NewItem(sb, types.NextLeaseIDKey, "next_lease_id", collections.Uint64Value),
		EscrowLiabilityUor: collections.NewItem(
			sb,
			types.EscrowLiabilityUorKey,
			"escrow_liability_uor",
			codec.CollValue[sdk.Coin](cdc),
		),
		LeaseActivationDeadlineQueue: collections.NewKeySet(
			sb,
			types.LeaseActivationDeadlineQueueKey,
			"lease_activation_deadline_queue",
			collections.PairKeyCodec(collections.Int64Key, collections.Uint64Key),
			// 该 KeySet 是 LeaseRecords 的派生索引，不代表独立业务记录。
			collections.WithKeySetSecondaryIndex(),
		),
		LeaseActivationCursorDeadline: collections.NewItem(
			sb,
			types.LeaseActivationCursorDeadlineKey,
			"lease_activation_cursor_deadline",
			collections.Int64Value,
		),
		LeaseActivationCursorID: collections.NewItem(
			sb,
			types.LeaseActivationCursorIDKey,
			"lease_activation_cursor_id",
			collections.Uint64Value,
		),
		LeaseExpiryQueue: collections.NewKeySet(
			sb,
			types.LeaseExpiryQueueKey,
			"lease_expiry_queue",
			collections.PairKeyCodec(collections.Int64Key, collections.Uint64Key),
		),
		ResourceOccupiedLeaseCount: collections.NewMap(
			sb,
			types.ResourceOccupiedLeaseCountKey,
			"resource_occupied_lease_count",
			collections.Uint64Key,
			collections.Uint64Value,
		),
		LeaseLifecycleBackfillCursor: collections.NewItem(
			sb,
			types.LeaseLifecycleBackfillCursorKey,
			"lease_lifecycle_backfill_cursor",
			collections.Uint64Value,
		),
		LeaseLifecycleIndexReady: collections.NewItem(
			sb,
			types.LeaseLifecycleIndexReadyKey,
			"lease_lifecycle_index_ready",
			collections.BoolValue,
		),
		LeaseExpiryCursorEndAt: collections.NewItem(
			sb,
			types.LeaseExpiryCursorEndAtKey,
			"lease_expiry_cursor_end_at",
			collections.Int64Value,
		),
		LeaseExpiryCursorID: collections.NewItem(
			sb,
			types.LeaseExpiryCursorIDKey,
			"lease_expiry_cursor_id",
			collections.Uint64Value,
		),
	}

	schema, err := sb.Build()
	if err != nil {
		panic(err)
	}
	k.Schema = schema

	return k
}

// GetAuthority 返回模块声明的装配 authority；参数签名权限以动态 AdminKeeper 为准。
func (k Keeper) GetAuthority() []byte {
	return k.authority
}
