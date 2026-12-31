package resource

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

	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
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

// RegisterServices 注册消息、查询和当前版本迁移，供协调升级时推进模块版本表。
func (am AppModule) RegisterServices(configurator module.Configurator) {
	// Resource 的 MsgServer 负责挂牌和租赁状态机，QueryServer 提供资源/租赁只读视图。
	types.RegisterMsgServer(configurator.MsgServer(), keeper.NewMsgServerImpl(am.keeper))
	types.RegisterQueryServer(configurator.QueryServer(), keeper.NewQueryServerImpl(am.keeper))
	// v7 只更新参数管理权限；租约托管、历史收款人及资源 owner 均不修改。
	if err := configurator.RegisterMigration(types.ModuleName, 6, func(sdk.Context) error { return nil }); err != nil {
		panic(fmt.Sprintf("failed to register x/%s migration from version 6 to 7: %v", types.ModuleName, err))
	}
}

// DefaultGenesis 返回模块默认 GenesisState，并编码为 json.RawMessage。
// 默认 GenesisState 由模块开发者维护，主要用于测试和链初始化。
func (am AppModule) DefaultGenesis(codec.JSONCodec) json.RawMessage {
	// Resource 默认 genesis 只初始化空资源市场，避免全新 API 返回内置演示资产。
	return am.cdc.MustMarshalJSON(types.DefaultGenesis())
}

// ValidateGenesis 校验 json.RawMessage 形式的 GenesisState 是否有效。
func (am AppModule) ValidateGenesis(_ codec.JSONCodec, _ client.TxEncodingConfig, bz json.RawMessage) error {
	var genState types.GenesisState
	if err := am.cdc.UnmarshalJSON(bz, &genState); err != nil {
		return fmt.Errorf("failed to unmarshal %s genesis state: %w", types.ModuleName, err)
	}

	// CLI 的 genesis validate 必须覆盖 Keeper 使用实际地址 codec 执行的 20 字节、非零与 canonical 校验，
	// 不能只跑 protobuf 业务字段校验后把坏 owner/lessee/operator 留到节点启动时才暴露。
	return am.keeper.ValidateGenesisState(genState)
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
// v5 把包月/包年租金改为“created 短期托管、激活即全额直付”；
// 字段和资金语义均与 v4 不兼容，项目按全新 Genesis 发布，不提供原地迁移。
// v6 将 created Lease 的主动取消权限从 lessee 收紧为默认 Resource Operator；
// 消息线格式和状态结构不变，但授权结果属于共识行为变化。项目按全新 Genesis 发布，不提供原地迁移。
// v7 接入动态 Admin 参数权限，从 v6 升级不改变现有状态结构。
func (AppModule) ConsensusVersion() uint64 { return 7 }

// BeginBlock 包含每个区块开始时自动触发的逻辑。
// Resource 模块在 BeginBlock 里分别处理 created 激活超时退款和 active 正常到期；
// 两类有界队列使用独立预算，保证退款与容量释放都不会因另一类积压而饥饿。
func (am AppModule) BeginBlock(ctx context.Context) error {
	return am.keeper.ProcessLeaseLifecycle(ctx)
}

// EndBlock 包含每个区块结束时自动触发的逻辑。
// end block 实现是可选的。
func (am AppModule) EndBlock(_ context.Context) error {
	return nil
}
