package app

import (
	"fmt"
	"path/filepath"

	"cosmossdk.io/core/appmodule"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"
	"github.com/cosmos/cosmos-sdk/types/module"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/cosmos/cosmos-sdk/x/tx/signing"
	"github.com/spf13/cast"

	evmmempool "github.com/cosmos/evm/mempool"
	precompiletypes "github.com/cosmos/evm/precompiles/types"
	evmsrv "github.com/cosmos/evm/server"
	srvflags "github.com/cosmos/evm/server/flags"
	"github.com/cosmos/evm/utils"
	erc20 "github.com/cosmos/evm/x/erc20"
	erc20keeper "github.com/cosmos/evm/x/erc20/keeper"
	erc20types "github.com/cosmos/evm/x/erc20/types"
	"github.com/cosmos/evm/x/feemarket"
	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/cosmos/evm/x/vm"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	registrykeeper "orchain/x/registry/keeper"
	resourcekeeper "orchain/x/resource/keeper"
	runkeeper "orchain/x/run/keeper"
)

const (
	// DefaultEVMChainID 保留现有测试网及无主网 Genesis 的默认签名域。
	DefaultEVMChainID uint64 = 786002
	// 主网和单机验收使用同一对链身份，由节点启动和创世校验共同使用。
	MainnetChainID           = "origins-1"
	MainnetEVMChainID uint64 = 786001
)

func init() {
	// 手动把 staking power reduction 从 micro(u) 口径切到 EVM 使用的 atto(a) 口径。
	sdk.DefaultPowerReduction = utils.AttoPowerReduction

	// 设置 EVM 默认 denom，确保 EVM 模块和 Bank metadata 使用同一 OR 资产口径。
	evmtypes.DefaultEVMDenom = sdk.DefaultBondDenom
	evmtypes.DefaultEVMDisplayDenom = amount.DisplayDenom
	evmtypes.DefaultEVMExtendedDenom = sdk.DefaultBondDenom

	// 默认激活官方静态 precompile 与 Origins 业务 precompile，保证 genesis 与运行时配置显式一致。
	// 这里影响运行时参数；app/genesis.go 还会把同一组地址写入默认 genesis，二者需要同步阅读。
	evmtypes.DefaultStaticPrecompiles = append(
		append([]string{}, evmtypes.AvailableStaticPrecompiles...),
		originsprecompile.RegistryPrecompileAddress,
		originsprecompile.RunPrecompileAddress,
		originsprecompile.ResourcePrecompileAddress,
		originsprecompile.AdminPrecompileAddress,
	)
}

// OriginsEVMCoinInfo 返回装配测试使用的 Origins 主资产信息，必须与 Bank metadata 的 uor -> orx 口径一致。
// EVM 0.7 的生产币种由 InitGenesis 或重启时的 HydrateGlobals 从链上状态恢复，不再使用 keeper fallback。
func OriginsEVMCoinInfo() evmtypes.EvmCoinInfo {
	return evmtypes.EvmCoinInfo{
		Denom:         sdk.DefaultBondDenom,
		ExtendedDenom: sdk.DefaultBondDenom,
		DisplayDenom:  amount.DisplayDenom,
		Decimals:      evmtypes.EighteenDecimals.Uint32(),
	}
}

// registerEVMModules 注册 EVM Keeper 和暂不支持依赖注入的 EVM 模块。
// 当前 Cosmos EVM 尚不能完全通过 app_config 装配，所以本项目在 depinject 之后手动创建 Keeper 和模块。
func (app *App) registerEVMModules(appOpts servertypes.AppOptions) error {
	// 从节点的 Genesis 决定签名域，验证者和 RPC 使用同一来源。
	chainID := GetEVMChainID(appOpts)

	// 注册 EVM 相关模块的 store key，这些模块目前不能完全通过 depinject 装配。
	if err := app.RegisterStores(
		storetypes.NewKVStoreKey(evmtypes.StoreKey),
		storetypes.NewKVStoreKey(feemarkettypes.StoreKey),
		storetypes.NewKVStoreKey(erc20types.StoreKey),
		storetypes.NewObjectStoreKey(evmtypes.ObjectKey),
	); err != nil {
		return err
	}

	// 初始化 EVM Keeper 所需的 tracer 和 fee market 依赖。
	tracer := cast.ToString(appOpts.Get(srvflags.EVMTracer))

	app.FeeMarketKeeper = feemarketkeeper.NewKeeper(
		app.appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.GetKey(feemarkettypes.StoreKey),
	)

	staticPrecompiles := precompiletypes.DefaultStaticPrecompiles(
		*app.StakingKeeper,
		app.DistrKeeper,
		app.BankKeeper,
		&app.Erc20Keeper,
		app.TransferKeeper,
		app.IBCKeeper.ChannelKeeper,
		app.IBCKeeper.ClientKeeper,
		*app.GovKeeper,
		app.SlashingKeeper,
		app.appCodec,
	)
	govPrecompileAddress := common.HexToAddress(evmtypes.GovPrecompileAddress)
	govPrecompile, ok := staticPrecompiles[govPrecompileAddress]
	if !ok || govPrecompile == nil {
		// 当前短期关闭全部治理写调用，但仍保留官方只读查询和未来升级入口；
		// 官方 precompile 缺失时无法安装统一治理开关，节点必须在启动期 fail-closed。
		return fmt.Errorf("official governance precompile %s is missing", govPrecompileAddress.Hex())
	}
	staticPrecompiles[govPrecompileAddress] = newPlatformExecutorGovPrecompileGuard(
		govPrecompile,
		app.appCodec,
		app.AuthKeeper.AddressCodec(),
		app.configuredPlatformExecutorAddresses,
	)
	stakingPrecompileAddress := common.HexToAddress(evmtypes.StakingPrecompileAddress)
	officialStakingPrecompile, ok := staticPrecompiles[stakingPrecompileAddress]
	if !ok || officialStakingPrecompile == nil {
		return fmt.Errorf("official staking precompile %s is missing", stakingPrecompileAddress.Hex())
	}
	stakingPolicy := tokenomicsStakingPolicy{
		staking:      app.StakingKeeper,
		params:       app.OrtokenomicsKeeper,
		accountCodec: app.AuthKeeper.AddressCodec(),
	}
	staticPrecompiles[stakingPrecompileAddress] = newTokenomicsStakingPrecompileGuard(
		officialStakingPrecompile,
		stakingPolicy,
		app.AuthKeeper.AddressCodec(),
	)
	// 业务 precompile 只作为 EVM 到原生 MsgServer 的薄适配层，实际状态变更仍由各模块 keeper 负责。
	// 例如 Solidity 调 registry.registerAgent，最终会进入 x/registry/keeper/msg_registry.go 的 RegisterAgent。
	staticPrecompiles[originsprecompile.RegistryAddress] = originsprecompile.NewRegistryPrecompile(
		app.AuthKeeper.AddressCodec(),
		registrykeeper.NewMsgServerImpl(app.RegistryKeeper),
	).WithPlatformExecutorProvider(app.configuredPlatformExecutorAddresses)
	staticPrecompiles[originsprecompile.RunAddress] = originsprecompile.NewRunPrecompile(
		app.AuthKeeper.AddressCodec(),
		runkeeper.NewMsgServerImpl(app.RunKeeper),
		app.RunKeeper,
	).WithPlatformExecutorProvider(app.configuredPlatformExecutorAddresses)
	staticPrecompiles[originsprecompile.ResourceAddress] = originsprecompile.NewResourcePrecompile(
		app.AuthKeeper.AddressCodec(),
		resourcekeeper.NewMsgServerImpl(app.ResourceKeeper),
		app.ResourceKeeper,
	).WithPlatformExecutorProvider(app.configuredPlatformExecutorAddresses)

	// 使用与原生交易相同的 Keeper；存量链需要在约定升级高度激活新地址。
	staticPrecompiles[originsprecompile.AdminAddress] = originsprecompile.NewAdminPrecompile(
		app.AuthKeeper.AddressCodec(), app.RegistryKeeper, app.RunKeeper, app.ResourceKeeper, app.OrtokenomicsKeeper,
	)

	// EVM 0.7 快照只支持 KV/Object store；旧 params 的 transient store 保留装配但不能传入，否则原生调用回滚会 panic。
	var snapshotKeys []storetypes.StoreKey
	for _, key := range app.GetStoreKeys() {
		switch key.(type) {
		case *storetypes.KVStoreKey, *storetypes.ObjectStoreKey:
			snapshotKeys = append(snapshotKeys, key)
		}
	}
	app.EVMKeeper = evmkeeper.NewKeeper(
		app.appCodec,
		app.GetKey(evmtypes.StoreKey),
		app.UnsafeFindStoreKey(evmtypes.ObjectKey),
		snapshotKeys,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AuthKeeper,
		app.BankKeeper,
		app.StakingKeeper,
		app.FeeMarketKeeper,
		&app.ConsensusParamsKeeper,
		&app.Erc20Keeper,
		chainID,
		tracer,
	).WithStaticPrecompiles(
		staticPrecompiles,
	)

	app.Erc20Keeper = erc20keeper.NewKeeper(
		app.GetKey(erc20types.StoreKey),
		app.appCodec,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AuthKeeper,
		app.BankKeeper,
		app.EVMKeeper,
		app.StakingKeeper,
		app.TransferKeeper,
	)

	// 注册 EVM、fee market、ERC20 模块到应用模块管理器。
	if err := app.RegisterModules(
		vm.NewAppModule(app.EVMKeeper, app.AuthKeeper, app.BankKeeper, app.AuthKeeper.AddressCodec()),
		feemarket.NewAppModule(app.FeeMarketKeeper),
		erc20.NewAppModule(app.Erc20Keeper, app.AuthKeeper),
	); err != nil {
		return err
	}

	return nil
}

// setEVMMempool 设置 EVM 优先 nonce mempool。
// Ethereum JSON-RPC 服务依赖该 mempool 处理 pending 交易和提案排序。
func (app *App) setEVMMempool(appOpts servertypes.AppOptions) {
	// 官方解析器沿用 app.toml 配置；重检器必须各自独立，避免两个子池共享可变状态。
	config := evmsrv.ResolveMempoolConfig(app.AnteHandler(), appOpts, app.Logger())
	config.BlockGasLimit = 50_000_000
	encoder := evmmempool.NewTxEncoder(app.txConfig)
	pool := evmmempool.NewMempool(
		app.CreateQueryContext, app.Logger(), app.EVMKeeper, app.FeeMarketKeeper, app.txConfig,
		evmmempool.NewTxRechecker(config.AnteHandler, encoder),
		evmmempool.NewTxRechecker(config.AnteHandler, encoder),
		config, evmsrv.GetCosmosPoolMaxTx(appOpts, app.Logger()),
	)
	// 包装器保留官方交易池行为，仅修复新块订阅取消后永久不刷新的问题。
	wrappedPool := &evmMempool{Mempool: pool, listener: evmBlockListener{logger: app.Logger(), notify: pool.NotifyNewBlock}}
	app.EVMMempool = wrappedPool
	app.SetMempool(wrappedPool)
	app.SetInsertTxHandler(pool.NewInsertTxHandler(app.TxDecode))
	app.SetReapTxsHandler(pool.NewReapTxsHandler())
	app.SetCheckTxHandler(pool.NewCheckTxHandler(app.TxDecode, evmsrv.GetMempoolCheckTxTimeout(appOpts, app.Logger())))
	// 保留默认提案验证和 EVM signer 提取，不采用跳过二次检查的可选优化。
	proposal := baseapp.NewDefaultProposalHandler(pool, app)
	proposal.SetSignerExtractionAdapter(evmmempool.NewEthSignerExtractionAdapter(sdkmempool.NewDefaultSignerExtractionAdapter()))
	app.SetPrepareProposal(proposal.PrepareProposalHandler())
}

// RegisterPendingTxListener 注册 pending 交易监听器，供 Ethereum JSON-RPC 订阅路径使用。
func (app *App) RegisterPendingTxListener(listener func(common.Hash)) {
	app.pendingTxListeners = append(app.pendingTxListeners, listener)
}

// SetClientCtx 设置 EVM 模块运行时需要的 client context。
func (app *App) SetClientCtx(ctx client.Context) {
	app.clientCtx = ctx
}

// GetMempool 返回应用当前使用的 EVM mempool。
// 该方法用于满足 Cosmos EVM 应用接口。
func (app *App) GetMempool() sdkmempool.ExtMempool {
	return app.EVMMempool
}

// GetEVMChainID 读取 Genesis 的链身份。节点本地参数不能覆盖已有链的签名域。
func GetEVMChainID(appOpts servertypes.AppOptions) uint64 {
	if appOpts != nil {
		home := cast.ToString(appOpts.Get(flags.FlagHome))
		if home != "" {
			genesis, err := genutiltypes.AppGenesisFromFile(filepath.Join(home, "config", "genesis.json"))
			if err == nil && genesis.ChainID == MainnetChainID {
				return MainnetEVMChainID
			}
		}
	}
	return DefaultEVMChainID
}

// RegisterEVM 手动注册 EVM 相关客户端模块。
// 当前 EVM 模块尚不完全支持依赖注入，因此客户端侧需要手动注册。
// 等 EVM 支持 App Wiring 后，这段适配可以移除。
func RegisterEVM(cdc codec.Codec, interfaceRegistry codectypes.InterfaceRegistry) map[string]appmodule.AppModule {
	modules := map[string]appmodule.AppModule{
		evmtypes.ModuleName:       vm.NewAppModule(nil, authkeeper.AccountKeeper{}, nil, interfaceRegistry.SigningContext().AddressCodec()),
		erc20types.ModuleName:     erc20.NewAppModule(erc20keeper.Keeper{}, authkeeper.AccountKeeper{}),
		feemarkettypes.ModuleName: feemarket.NewAppModule(feemarketkeeper.Keeper{}),
	}

	for _, m := range modules {
		if mr, ok := m.(module.AppModuleBasic); ok {
			mr.RegisterInterfaces(cdc.InterfaceRegistry())
		}
	}

	return modules
}

// ProvideMsgEthereumTxCustomGetSigner 为 MsgEthereumTx 提供 Cosmos EVM 自定义 signer。
func ProvideMsgEthereumTxCustomGetSigner() signing.CustomGetSigner {
	return evmtypes.MsgEthereumTxCustomGetSigner
}
