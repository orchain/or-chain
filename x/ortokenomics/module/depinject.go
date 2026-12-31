package ortokenomics

import (
	"cosmossdk.io/core/address"
	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/core/store"
	"cosmossdk.io/depinject"
	"cosmossdk.io/depinject/appconfig"
	"github.com/cosmos/cosmos-sdk/codec"

	"orchain/x/ortokenomics/keeper"
	"orchain/x/ortokenomics/types"
)

var _ depinject.OnePerModuleType = AppModule{}

func (AppModule) IsOnePerModuleType() {}

func init() {
	appconfig.Register(&types.Module{}, appconfig.Provide(ProvideModule))
}

type ModuleInputs struct {
	depinject.In

	Config        *types.Module
	StoreService  store.KVStoreService
	Cdc           codec.Codec
	AddressCodec  address.Codec
	BankKeeper    types.BankKeeper
	StakingKeeper types.StakingKeeper
	// DistributionKeeper 由 SDK 模块注入，使 Gas 与出块奖励共用真实奖励账本。
	DistributionKeeper types.DistributionKeeper
	SlashingKeeper     types.SlashingKeeper
	UpgradeKeeper      types.UpgradeKeeper
}

type ModuleOutputs struct {
	depinject.Out

	OrtokenomicsKeeper keeper.Keeper
	Module             appmodule.AppModule
}

// ProvideModule 装配 Bank、Staking 和标准 Distribution 的最小奖励能力。
func ProvideModule(in ModuleInputs) ModuleOutputs {
	k := keeper.NewKeeper(in.StoreService, in.Cdc, in.AddressCodec, in.BankKeeper, in.StakingKeeper, in.DistributionKeeper, in.SlashingKeeper, in.UpgradeKeeper)
	return ModuleOutputs{OrtokenomicsKeeper: k, Module: NewAppModule(in.Cdc, k)}
}
