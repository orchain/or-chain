package keeper

import (
	"fmt"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/address"
	corestore "cosmossdk.io/core/store"
	"github.com/cosmos/cosmos-sdk/codec"

	"orchain/x/registry/types"
)

type Keeper struct {
	storeService corestore.KVStoreService
	cdc          codec.Codec
	addressCodec address.Codec
	// addressCodec 来自 app 注入，决定本模块如何把 origins1... 字符串和账户 bytes 互转。
	// MsgServer 与 Genesis 校验都走同一个 codec，避免测试地址和运行时地址格式不一致。
	// authority 保留模块装配配置；参数交易的实际权限统一由当前链上 Admin 决定。
	authority []byte
	// adminKeeper 每次读取链上当前 Admin，避免把初始钱包固化在构造配置中。
	adminKeeper types.AdminKeeper

	Schema collections.Schema
	Params collections.Item[types.Params]

	// Agents 保存所有 Agent 主记录，key 为 agent_id。
	Agents collections.Map[uint64, types.Agent]
	// Workflows 保存所有 Workflow 主记录，key 为 workflow_id。
	Workflows collections.Map[uint64, types.Workflow]
	// NextAgentID 保存下一个 Agent 自增 ID。
	NextAgentID collections.Item[uint64]
	// NextWorkflowID 保存下一个 Workflow 自增 ID。
	NextWorkflowID collections.Item[uint64]
}

func NewKeeper(
	storeService corestore.KVStoreService,
	cdc codec.Codec,
	addressCodec address.Codec,
	authority []byte,
	adminKeeper types.AdminKeeper,
) Keeper {
	// keeper 构造阶段先校验 authority，启动时暴露配置错误，比等到治理交易执行时再失败更好排查。
	// Cosmos SDK 的 Bech32 codec 会把空 bytes 转成空字符串且不返回错误，因此需要单独拒绝空 authority。
	if len(authority) == 0 {
		panic("invalid authority address: cannot be empty")
	}
	if len(authority) != evmAddressLength {
		// 治理 creator 与 Registry/EVM 账户共用 20 字节地址域；变长 authority 即使能编码，也无法保持统一身份语义。
		panic(fmt.Sprintf("invalid authority address: address must be exactly %d bytes", evmAddressLength))
	}
	if isZeroRegistryAddressBytes(authority) {
		// 全零 authority 没有可用签名者，接受它会让 MsgUpdateParams 永久不可执行，因此节点启动期必须失败。
		panic("invalid authority address: address must not be zero")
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

		Params: collections.NewItem(sb, types.ParamsKey, "params", codec.CollValue[types.Params](cdc)),
		Agents: collections.NewMap(
			sb,
			types.AgentsKey,
			"agents",
			collections.Uint64Key,
			codec.CollValue[types.Agent](cdc),
		),
		Workflows: collections.NewMap(
			sb,
			types.WorkflowsKey,
			"workflows",
			collections.Uint64Key,
			codec.CollValue[types.Workflow](cdc),
		),
		NextAgentID:    collections.NewItem(sb, types.NextAgentIDKey, "next_agent_id", collections.Uint64Value),
		NextWorkflowID: collections.NewItem(sb, types.NextWorkflowIDKey, "next_workflow_id", collections.Uint64Value),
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
