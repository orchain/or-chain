package registry

import (
	"context"
	"encoding/json"
	"fmt"

	"cosmossdk.io/core/appmodule"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/grpc-ecosystem/grpc-gateway/runtime"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

var (
	_ module.AppModuleBasic = (*AppModule)(nil)
	_ module.HasGenesis     = (*AppModule)(nil)
	_ module.HasServices    = (*AppModule)(nil)

	_ appmodule.AppModule       = (*AppModule)(nil)
	_ appmodule.HasBeginBlocker = (*AppModule)(nil)
	_ appmodule.HasEndBlocker   = (*AppModule)(nil)
)

// AppModule 实现模块需要提供的 AppModule 接口方法。
type AppModule struct {
	cdc        codec.Codec
	keeper     keeper.Keeper
	authKeeper types.AuthKeeper
	bankKeeper types.BankKeeper
}

func NewAppModule(
	cdc codec.Codec,
	keeper keeper.Keeper,
	authKeeper types.AuthKeeper,
	bankKeeper types.BankKeeper,
) AppModule {
	return AppModule{
		cdc:        cdc,
		keeper:     keeper,
		authKeeper: authKeeper,
		bankKeeper: bankKeeper,
	}
}

// IsAppModule 实现 appmodule.AppModule 接口标记方法。
func (AppModule) IsAppModule() {}

// Name 返回模块名称。
func (AppModule) Name() string {
	return types.ModuleName
}

// RegisterLegacyAminoCodec 注册模块 legacy amino codec。
func (AppModule) RegisterLegacyAminoCodec(*codec.LegacyAmino) {}

// RegisterGRPCGatewayRoutes 注册模块 gRPC Gateway 路由。
func (AppModule) RegisterGRPCGatewayRoutes(clientCtx client.Context, mux *runtime.ServeMux) {
	if err := types.RegisterQueryHandlerClient(clientCtx.CmdContext, mux, types.NewQueryClient(clientCtx)); err != nil {
		panic(err)
	}
}

// RegisterInterfaces 注册模块接口类型及其 proto.Message 具体实现。
func (AppModule) RegisterInterfaces(registrar codectypes.InterfaceRegistry) {
	types.RegisterInterfaces(registrar)
}

// RegisterServices 注册模块 MsgServer、QueryServer 和逐版本状态迁移。
func (am AppModule) RegisterServices(configurator module.Configurator) {
	// 使用 Configurator 区分交易与查询服务，并让 Cosmos SDK 的升级管理器持有迁移处理器。
	types.RegisterMsgServer(configurator.MsgServer(), keeper.NewMsgServerImpl(am.keeper))
	types.RegisterQueryServer(configurator.QueryServer(), keeper.NewQueryServerImpl(am.keeper))
	if err := configurator.RegisterMigration(types.ModuleName, 2, func(ctx sdk.Context) error {
		// Cosmos SDK v0.53 的 sdk.Context 已直接实现 context.Context；
		// 原样传递仍保留升级块的 MultiStore 与区块信息，同时避免使用已废弃的包装函数。
		return am.keeper.Migrate2To3(ctx)
	}); err != nil {
		panic(fmt.Sprintf("failed to register x/%s migration from version 2 to 3: %v", types.ModuleName, err))
	}
	// v4 只改变参数权限与兼容校验，已有目录和 Params 编码保持原样。
	if err := configurator.RegisterMigration(types.ModuleName, 3, func(sdk.Context) error { return nil }); err != nil {
		panic(fmt.Sprintf("failed to register x/%s migration from version 3 to 4: %v", types.ModuleName, err))
	}
}

// DefaultGenesis 返回模块默认 GenesisState，并编码为 json.RawMessage。
// 默认 GenesisState 由模块开发者维护，主要用于测试和链初始化。
func (am AppModule) DefaultGenesis(codec.JSONCodec) json.RawMessage {
	// app.DefaultGenesis 会收集每个模块的默认 genesis；Registry 默认只输出空业务账本和自增 ID。
	return am.cdc.MustMarshalJSON(types.DefaultGenesis())
}

// ValidateGenesis 校验 json.RawMessage 形式的 GenesisState 是否有效。
func (am AppModule) ValidateGenesis(_ codec.JSONCodec, _ client.TxEncodingConfig, bz json.RawMessage) error {
	var genState types.GenesisState
	if err := am.cdc.UnmarshalJSON(bz, &genState); err != nil {
		return fmt.Errorf("failed to unmarshal %s genesis state: %w", types.ModuleName, err)
	}

	// Keeper 的纯校验同时覆盖 20 字节非零 owner、重复 ID 和必需 next_id；
	// 这里复用它，确保 CLI `genesis validate` 与真正 InitGenesis 的接受集合完全一致。
	return am.keeper.ValidateGenesis(genState)
}

// InitGenesis 执行模块 genesis 初始化，不返回验证者集合更新。
func (am AppModule) InitGenesis(ctx sdk.Context, _ codec.JSONCodec, gs json.RawMessage) {
	var genState types.GenesisState
	// 根据 genesis state 初始化模块全局索引。
	if err := am.cdc.UnmarshalJSON(gs, &genState); err != nil {
		panic(fmt.Errorf("failed to unmarshal %s genesis state: %w", types.ModuleName, err))
	}

	if err := am.keeper.InitGenesis(ctx, genState); err != nil {
		panic(fmt.Errorf("failed to initialize %s genesis state: %w", types.ModuleName, err))
	}
}

// ExportGenesis 导出模块 genesis 状态，并编码为原始 JSON 字节。
func (am AppModule) ExportGenesis(ctx sdk.Context, _ codec.JSONCodec) json.RawMessage {
	genState, err := am.keeper.ExportGenesis(ctx)
	if err != nil {
		panic(fmt.Errorf("failed to export %s genesis state: %w", types.ModuleName, err))
	}

	bz, err := am.cdc.MarshalJSON(genState)
	if err != nil {
		panic(fmt.Errorf("failed to marshal %s genesis state: %w", types.ModuleName, err))
	}

	return bz
}

// ConsensusVersion 是模块发生状态破坏性变更时需要递增的版本号。
// 每次引入共识破坏性变更都应递增该值。
// 为避免错误或空版本，初始版本应设置为 1。
// v2 要求 Genesis 显式初始化发号序列，并移除普通交易中的全表最大 ID 扫描。
// v3 新增 agent_type、cover_uri、metadata_uri 长度参数，并通过迁移回填旧 Params。
// v4 将参数管理接入动态 Admin，并拒绝破坏存量目录的长度收紧。
func (AppModule) ConsensusVersion() uint64 { return 4 }

// BeginBlock 包含每个区块开始时自动触发的逻辑。
// begin block 实现是可选的。
func (am AppModule) BeginBlock(_ context.Context) error {
	return nil
}

// EndBlock 包含每个区块结束时自动触发的逻辑。
// end block 实现是可选的。
func (am AppModule) EndBlock(_ context.Context) error {
	return nil
}
