package ortokenomics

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

	"orchain/x/ortokenomics/keeper"
	"orchain/x/ortokenomics/types"
)

var (
	_ module.AppModuleBasic     = (*AppModule)(nil)
	_ module.HasGenesis         = (*AppModule)(nil)
	_ module.HasServices        = (*AppModule)(nil)
	_ appmodule.AppModule       = (*AppModule)(nil)
	_ appmodule.HasBeginBlocker = (*AppModule)(nil)
	_ appmodule.HasEndBlocker   = (*AppModule)(nil)
)

type AppModule struct {
	cdc    codec.Codec
	keeper keeper.Keeper
}

func NewAppModule(cdc codec.Codec, k keeper.Keeper) AppModule { return AppModule{cdc: cdc, keeper: k} }
func (AppModule) IsAppModule()                                {}
func (AppModule) Name() string                                { return types.ModuleName }
func (AppModule) RegisterLegacyAminoCodec(*codec.LegacyAmino) {}

func (AppModule) RegisterInterfaces(registrar codectypes.InterfaceRegistry) {
	types.RegisterInterfaces(registrar)
}

func (AppModule) RegisterGRPCGatewayRoutes(clientCtx client.Context, mux *runtime.ServeMux) {
	if err := types.RegisterQueryHandlerClient(clientCtx.CmdContext, mux, types.NewQueryClient(clientCtx)); err != nil {
		panic(err)
	}
}

func (am AppModule) RegisterServices(configurator module.Configurator) {
	types.RegisterMsgServer(configurator.MsgServer(), keeper.NewMsgServerImpl(am.keeper))
	types.RegisterQueryServer(configurator.QueryServer(), keeper.NewQueryServerImpl(am.keeper))
}

// DefaultGenesis 保持 Admin 为空，强制主网 Genesis 明确填写真实管理钱包后才能通过校验。
func (am AppModule) DefaultGenesis(codec.JSONCodec) json.RawMessage {
	return am.cdc.MustMarshalJSON(types.DefaultGenesis())
}

func (am AppModule) ValidateGenesis(_ codec.JSONCodec, _ client.TxEncodingConfig, data json.RawMessage) error {
	var genesis types.GenesisState
	if err := am.cdc.UnmarshalJSON(data, &genesis); err != nil {
		return fmt.Errorf("decode %s genesis: %w", types.ModuleName, err)
	}
	return am.keeper.ValidateGenesis(genesis)
}

func (am AppModule) InitGenesis(ctx sdk.Context, _ codec.JSONCodec, data json.RawMessage) {
	var genesis types.GenesisState
	if err := am.cdc.UnmarshalJSON(data, &genesis); err != nil {
		panic(fmt.Errorf("decode %s genesis: %w", types.ModuleName, err))
	}
	if err := am.keeper.InitGenesis(ctx, genesis); err != nil {
		panic(fmt.Errorf("initialize %s genesis: %w", types.ModuleName, err))
	}
}

func (am AppModule) ExportGenesis(ctx sdk.Context, _ codec.JSONCodec) json.RawMessage {
	genesis, err := am.keeper.ExportGenesis(ctx)
	if err != nil {
		panic(fmt.Errorf("export %s genesis: %w", types.ModuleName, err))
	}
	return am.cdc.MustMarshalJSON(genesis)
}

func (AppModule) ConsensusVersion() uint64 { return 1 }

// BeginBlock 先销毁上一块 Gas 费，再按本块开始时的有效质押计算新增奖励。
func (am AppModule) BeginBlock(ctx context.Context) error {
	return am.keeper.ProcessBlock(ctx)
}

// EndBlock 在标准 Staking EndBlock 之前执行到期退出。这样目标块奖励先完整分配，
// 退出后的 Validator 集合和投票权又能由同一高度的 Staking EndBlock 正确计算并提交。
func (am AppModule) EndBlock(ctx context.Context) error {
	return am.keeper.ProcessScheduledExits(ctx)
}
