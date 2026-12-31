package run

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

	"orchain/x/run/keeper"
	"orchain/x/run/types"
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
}

func NewAppModule(
	cdc codec.Codec,
	keeper keeper.Keeper,
	authKeeper types.AuthKeeper,
) AppModule {
	return AppModule{
		cdc:        cdc,
		keeper:     keeper,
		authKeeper: authKeeper,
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

// RegisterServices 通过 Configurator 注册消息、查询及当前版本的无状态变更迁移。
func (am AppModule) RegisterServices(configurator module.Configurator) {
	// Run MsgServer 负责全局授权、直接扣费与生命周期，QueryServer 提供授权和流水审计视图。
	types.RegisterMsgServer(configurator.MsgServer(), keeper.NewMsgServerImpl(am.keeper))
	types.RegisterQueryServer(configurator.QueryServer(), keeper.NewQueryServerImpl(am.keeper))
	// v6 仅改变参数签名权限，不改写授权、消费流水或 Run 快照。
	if err := configurator.RegisterMigration(types.ModuleName, 5, func(sdk.Context) error { return nil }); err != nil {
		panic(fmt.Sprintf("failed to register x/%s migration from version 5 to 6: %v", types.ModuleName, err))
	}
}

// DefaultGenesis 返回模块默认 GenesisState，并编码为 json.RawMessage。
// 默认 GenesisState 由模块开发者维护，主要用于测试和链初始化。
func (am AppModule) DefaultGenesis(codec.JSONCodec) json.RawMessage {
	// Run 默认 genesis 只提供空流水账本，真实执行记录必须由交易创建。
	return am.cdc.MustMarshalJSON(types.DefaultGenesis())
}

// ValidateGenesis 校验 json.RawMessage 形式的 GenesisState 是否有效。
func (am AppModule) ValidateGenesis(_ codec.JSONCodec, _ client.TxEncodingConfig, bz json.RawMessage) error {
	var genState types.GenesisState
	if err := am.cdc.UnmarshalJSON(bz, &genState); err != nil {
		return fmt.Errorf("failed to unmarshal %s genesis state: %w", types.ModuleName, err)
	}

	return genState.Validate()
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
// v5 删除不可验证且不参与结算的 progress_percent；
// v5 之前的计费结构需要独立迁移方案；此处只支持下方声明的 v5→v6 权限升级。
// v6 使用链上当前 Admin 管理参数，从 v5 升级时存储保持原样。
func (AppModule) ConsensusVersion() uint64 { return 6 }

// BeginBlock 包含每个区块开始时自动触发的逻辑。
// Run 模块在 BeginBlock 里处理超时失败；Run 没有冻结资金，因此超时只改变状态，不产生退款。
func (am AppModule) BeginBlock(ctx context.Context) error {
	return am.keeper.FailTimedOutRuns(ctx)
}

// EndBlock 包含每个区块结束时自动触发的逻辑。
// end block 实现是可选的。
func (am AppModule) EndBlock(_ context.Context) error {
	return nil
}
