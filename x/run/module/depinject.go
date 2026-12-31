package run

import (
	"cosmossdk.io/core/address"
	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/store"
	"cosmossdk.io/depinject"
	"cosmossdk.io/depinject/appconfig"
	"github.com/cosmos/cosmos-sdk/codec"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"orchain/x/run/keeper"
	"orchain/x/run/types"
)

var _ depinject.OnePerModuleType = AppModule{}

// IsOnePerModuleType 实现 depinject.OnePerModuleType 接口，确保每个模块只注入一个配置实例。
func (AppModule) IsOnePerModuleType() {}

func init() {
	appconfig.Register(
		&types.Module{},
		appconfig.Provide(ProvideModule),
	)
}

type ModuleInputs struct {
	depinject.In

	// AdminKeeper 为必需依赖，三个业务模块与 Tokenomics 共用可轮换的管理员身份。
	AdminKeeper types.AdminKeeper

	Config       *types.Module
	StoreService store.KVStoreService
	Cdc          codec.Codec
	AddressCodec address.Codec

	AuthKeeper     types.AuthKeeper
	RegistryKeeper types.RegistryKeeper
	BankKeeper     types.BankKeeper
}

type ModuleOutputs struct {
	depinject.Out

	RunKeeper keeper.Keeper
	Module    appmodule.AppModule
}

func ProvideModule(in ModuleInputs) ModuleOutputs {
	// 未显式配置 authority 时默认使用治理模块账户。
	authority := authtypes.NewModuleAddress(types.GovModuleName)
	if in.Config.Authority != "" {
		authority = authtypes.NewModuleAddressOrBech32Address(in.Config.Authority)
	}
	// RegistryKeeper 提供定价和 owner 快照，BankKeeper 负责逐笔直接扣款与付款。
	k := keeper.NewKeeper(
		in.StoreService,
		in.Cdc,
		in.AddressCodec,
		authority,
		in.RegistryKeeper,
		in.BankKeeper,
		in.AdminKeeper,
	)
	m := NewAppModule(in.Cdc, k, in.AuthKeeper)

	return ModuleOutputs{RunKeeper: k, Module: m}
}
