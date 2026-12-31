package keeper

import (
	"bytes"
	"fmt"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/address"
	corestore "cosmossdk.io/core/store"
	"github.com/cosmos/cosmos-sdk/codec"

	"orchain/x/run/types"
)

type Keeper struct {
	storeService corestore.KVStoreService
	cdc          codec.Codec
	addressCodec address.Codec
	// addressCodec 用于校验 creator/operator，保证原生交易和 EVM precompile 映射地址一致。
	// authority 保留模块装配配置；参数交易的实际权限统一由当前链上 Admin 决定。
	authority []byte
	// adminKeeper 每次读取链上当前 Admin，避免把初始钱包固化在构造配置中。
	adminKeeper types.AdminKeeper

	Schema collections.Schema
	Params collections.Item[types.Params]
	// Runs 保存所有 AgentRun / WorkflowRun 主记录。
	Runs collections.Map[uint64, types.Run]
	// NextRunID 保存下一条 Run 自增 ID。
	NextRunID collections.Item[uint64]
	// Authorizations 保存所有历史授权，授权终止后仍保留以便审计旧 Run。
	Authorizations collections.Map[uint64, types.RunSpendAuthorization]
	// CurrentAuthorizationByOwner 保存每个规范 owner 当前可管理的授权编号。
	CurrentAuthorizationByOwner collections.Map[string, uint64]
	// NextAuthorizationID 保存下一条不可复用授权自增 ID。
	NextAuthorizationID collections.Item[uint64]
	// RunUsageCharges 保存 (run_id, usage_sequence) 唯一扣费流水。
	RunUsageCharges collections.Map[collections.Pair[uint64, uint64], types.RunUsageCharge]
	// AuthorizationChargeIndex 保存授权到消费流水主键的二级索引，不复制金额。
	AuthorizationChargeIndex collections.KeySet[collections.Pair[uint64, collections.Pair[uint64, uint64]]]
	// RunExpiryQueue 只索引 pending/running Run，按绝对 expires_at 排序以避免 BeginBlock 全表扫描。
	RunExpiryQueue collections.KeySet[collections.Pair[int64, uint64]]
	// 过期游标使单条损坏候选不会长期阻塞同一秒后面的健康 Run。
	RunExpiryCursorAt collections.Item[int64]
	RunExpiryCursorID collections.Item[uint64]

	// registryKeeper 用于创建 Run 前读取目标 Agent/Workflow，并锁定不可变的计费与收款人快照。
	registryKeeper types.RegistryKeeper
	// bankKeeper 负责查询 owner 可用余额，并在每笔确认用量时直接向 payee 付款。
	bankKeeper types.BankKeeper
}

func NewKeeper(
	storeService corestore.KVStoreService,
	cdc codec.Codec,
	addressCodec address.Codec,
	authority []byte,
	registryKeeper types.RegistryKeeper,
	bankKeeper types.BankKeeper,
	adminKeeper types.AdminKeeper,
) Keeper {
	// authority、operator 等地址都由同一个 addressCodec 校验，避免模块之间地址格式不一致。
	if len(authority) == 0 || bytes.Equal(authority, make([]byte, len(authority))) {
		// codec 可以把非空全零 bytes 编成合法 Bech32，但该地址没有可签名私钥；
		// 作为治理 authority 会永久锁死 Params 更新，应用装配阶段必须直接失败。
		panic("run authority must not be empty or the zero address")
	}
	if len(authority) != evmAccountAddressLength {
		// Bech32 允许变长 payload，但 Run 的原生治理签名者、EVM caller 与事件 address 共用精确 20 字节账户域。
		panic(fmt.Sprintf("run authority must be exactly %d bytes", evmAccountAddressLength))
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
		authority:    authority,
		adminKeeper:  adminKeeper,
		Params:       collections.NewItem(sb, types.ParamsKey, "params", codec.CollValue[types.Params](cdc)),
		Runs: collections.NewMap(
			sb,
			types.RunsKey,
			"runs",
			collections.Uint64Key,
			codec.CollValue[types.Run](cdc),
		),
		NextRunID: collections.NewItem(sb, types.NextRunIDKey, "next_run_id", collections.Uint64Value),
		Authorizations: collections.NewMap(
			sb,
			types.RunAuthorizationsKey,
			"run_authorizations",
			collections.Uint64Key,
			codec.CollValue[types.RunSpendAuthorization](cdc),
		),
		CurrentAuthorizationByOwner: collections.NewMap(
			sb,
			types.CurrentAuthorizationByOwnerKey,
			"current_authorization_by_owner",
			collections.StringKey,
			collections.Uint64Value,
		),
		NextAuthorizationID: collections.NewItem(
			sb,
			types.NextAuthorizationIDKey,
			"next_authorization_id",
			collections.Uint64Value,
		),
		RunUsageCharges: collections.NewMap(
			sb,
			types.RunUsageChargesKey,
			"run_usage_charges",
			collections.PairKeyCodec(collections.Uint64Key, collections.Uint64Key),
			codec.CollValue[types.RunUsageCharge](cdc),
		),
		AuthorizationChargeIndex: collections.NewKeySet(
			sb,
			types.AuthorizationChargeIndexKey,
			"authorization_charge_index",
			collections.PairKeyCodec(
				collections.Uint64Key,
				collections.PairKeyCodec(collections.Uint64Key, collections.Uint64Key),
			),
			// 该集合只为授权流水分页提供定位，不是独立账务记录。
			collections.WithKeySetSecondaryIndex(),
		),
		RunExpiryQueue: collections.NewKeySet(
			sb,
			types.RunExpiryQueueKey,
			"run_expiry_queue",
			collections.PairKeyCodec(collections.Int64Key, collections.Uint64Key),
			// 该 KeySet 是 Runs 的派生索引，不是独立业务对象；标记为 secondary 可避免状态 schema 把它误展示为主集合。
			collections.WithKeySetSecondaryIndex(),
		),
		RunExpiryCursorAt: collections.NewItem(sb, types.RunExpiryCursorAtKey, "run_expiry_cursor_at", collections.Int64Value),
		RunExpiryCursorID: collections.NewItem(sb, types.RunExpiryCursorIDKey, "run_expiry_cursor_id", collections.Uint64Value),
		registryKeeper:    registryKeeper,
		bankKeeper:        bankKeeper,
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
