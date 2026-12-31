package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"
	"github.com/grpc-ecosystem/grpc-gateway/runtime"

	"orchain/app"
)

type originsGenesisModuleBasic struct {
	module.AppModuleBasic
	genesisBasics module.HasGenesisBasics
	patchGenesis  func(codec.JSONCodec, app.GenesisState)
}

func newOriginsBasicManager(basicManager module.BasicManager) module.BasicManager {
	wrapped := make(module.BasicManager, len(basicManager))
	for name, moduleBasic := range basicManager {
		wrapped[name] = moduleBasic
	}
	wrapped[banktypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[banktypes.ModuleName],
		app.EnsureOriginsBankGenesis,
	)
	wrapped[evmtypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[evmtypes.ModuleName],
		app.EnsureOriginsEVMGenesis,
	)
	wrapped[minttypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[minttypes.ModuleName],
		app.EnsureOriginsMintGenesis,
	)
	wrapped[slashingtypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[slashingtypes.ModuleName],
		app.EnsureOriginsSlashingGenesis,
	)
	// init 与 multi-node 都从 BasicManager 取创世参数，必须同步 24 小时解押和现有佣金下限。
	wrapped[stakingtypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[stakingtypes.ModuleName],
		app.EnsureOriginsStakingGenesis,
	)
	wrapped[feemarkettypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[feemarkettypes.ModuleName],
		app.EnsureOriginsFeeMarketGenesis,
	)
	wrapped[icatypes.ModuleName] = newOriginsGenesisModuleBasic(
		basicManager[icatypes.ModuleName],
		app.EnsureOriginsICAGenesis,
	)
	return wrapped
}

func newOriginsGenesisModuleBasic(
	moduleBasic module.AppModuleBasic,
	patchGenesis func(codec.JSONCodec, app.GenesisState),
) originsGenesisModuleBasic {
	genesisBasics, _ := moduleBasic.(module.HasGenesisBasics)
	return originsGenesisModuleBasic{
		AppModuleBasic: moduleBasic,
		genesisBasics:  genesisBasics,
		patchGenesis:   patchGenesis,
	}
}

func (m originsGenesisModuleBasic) RegisterLegacyAminoCodec(cdc *codec.LegacyAmino) {
	m.AppModuleBasic.RegisterLegacyAminoCodec(cdc)
}

func (m originsGenesisModuleBasic) RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	m.AppModuleBasic.RegisterInterfaces(registry)
}

func (m originsGenesisModuleBasic) RegisterGRPCGatewayRoutes(clientCtx client.Context, mux *runtime.ServeMux) {
	m.AppModuleBasic.RegisterGRPCGatewayRoutes(clientCtx, mux)
}

func (m originsGenesisModuleBasic) DefaultGenesis(cdc codec.JSONCodec) json.RawMessage {
	rawGenesis := m.genesisBasics.DefaultGenesis(cdc)
	genesis := app.GenesisState{
		m.Name(): rawGenesis,
	}
	// genutil 的 init / testnet 命令只调用 BasicManager.DefaultGenesis；
	// 这里补齐应用级默认 genesis，保证 CLI 初始化和 App.DefaultGenesis 口径一致。
	m.patchGenesis(cdc, genesis)
	return genesis[m.Name()]
}

// ValidateGenesis 兼容旧 mint Genesis 中尚不存在的 max_supply，其余模块仍使用原始校验入口。
func (m originsGenesisModuleBasic) ValidateGenesis(cdc codec.JSONCodec, txConfig client.TxEncodingConfig, rawGenesis json.RawMessage) error {
	if m.Name() != minttypes.ModuleName {
		return m.genesisBasics.ValidateGenesis(cdc, txConfig, rawGenesis)
	}
	var state minttypes.GenesisState
	if err := cdc.UnmarshalJSON(rawGenesis, &state); err != nil {
		return fmt.Errorf("failed to unmarshal mint genesis state: %w", err)
	}
	if state.Params.MaxSupply.IsNil() {
		// 仅缺字段属于旧格式；显式 null 等无效值不得借兼容逻辑绕过校验，同时覆盖 protobuf 的两种字段名。
		var fields struct {
			Params map[string]json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(rawGenesis, &fields); err != nil {
			return fmt.Errorf("failed to read mint genesis params: %w", err)
		}
		if fields.Params["max_supply"] != nil || fields.Params["maxSupply"] != nil {
			return fmt.Errorf("mint max_supply must not be null or empty")
		}
		// SDK 默认 0 表示 mint 不设供应上限；只赋值内存副本，原 Genesis 与链上状态均不改写。
		state.Params.MaxSupply = minttypes.DefaultParams().MaxSupply
	}
	// 直接复用 SDK 对 Params 和 Minter 的完整校验，避免重编码把其他缺失字段也误补为零。
	return minttypes.ValidateGenesis(state)
}
