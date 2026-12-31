package app

import (
	"io"

	clienthelpers "cosmossdk.io/client/v2/helpers"
	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/depinject"
	"cosmossdk.io/log/v2"
	circuitkeeper "github.com/cosmos/cosmos-sdk/contrib/x/circuit/keeper"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	feegrantkeeper "github.com/cosmos/cosmos-sdk/x/feegrant/keeper"
	upgradekeeper "github.com/cosmos/cosmos-sdk/x/upgrade/keeper"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/baseapp/txnrunner"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/server"
	"github.com/cosmos/cosmos-sdk/server/api"
	"github.com/cosmos/cosmos-sdk/server/config"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	consensuskeeper "github.com/cosmos/cosmos-sdk/x/consensus/keeper"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	mintkeeper "github.com/cosmos/cosmos-sdk/x/mint/keeper"
	paramskeeper "github.com/cosmos/cosmos-sdk/x/params/keeper"
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	evmante "github.com/cosmos/evm/ante"
	evmcryptocodec "github.com/cosmos/evm/crypto/codec"
	evmsrvflags "github.com/cosmos/evm/server/flags"
	erc20keeper "github.com/cosmos/evm/x/erc20/keeper"
	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	"github.com/cosmos/evm/x/vm"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"
	vmrunner "github.com/cosmos/evm/x/vm/runner"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	icacontrollerkeeper "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/controller/keeper"
	icahostkeeper "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/host/keeper"
	ibctransferkeeper "github.com/cosmos/ibc-go/v11/modules/apps/transfer/keeper"
	ibckeeper "github.com/cosmos/ibc-go/v11/modules/core/keeper"
	_ "github.com/ethereum/go-ethereum/eth/tracers/js"
	_ "github.com/ethereum/go-ethereum/eth/tracers/native"
	"github.com/spf13/cast"

	"orchain/docs"
	ortokenomicsmodulekeeper "orchain/x/ortokenomics/keeper"
	registrymodulekeeper "orchain/x/registry/keeper"
	resourcemodulekeeper "orchain/x/resource/keeper"
	runmodulekeeper "orchain/x/run/keeper"
)

const BaseDenomUnit int64 = 18

const (
	// Name 是链应用在 CLI、home 目录和环境变量中的统一运行名，固定为 origins。
	Name = "origins"
	// AccountAddressPrefix 是链上账户地址前缀，保证原生地址统一显示为 origins1...。
	AccountAddressPrefix = "origins"
	// ChainCoinType 是 Cosmos 默认 coin type，沿用 Ignite 默认值以减少钱包派生路径改动。
	ChainCoinType = 118
)

// DefaultNodeHome 是应用守护进程默认使用的 home 目录。
var DefaultNodeHome string

var (
	_ runtime.AppI            = (*App)(nil)
	_ servertypes.Application = (*App)(nil)
)

// App 扩展 ABCI 应用，并导出测试和辅助函数需要直接访问的主要参数。
// 这些导出字段主要服务本地链初始化、模拟测试和模块装配，业务代码仍应优先走 Keeper / Msg / Query 接口。
type App struct {
	*runtime.App
	legacyAmino       *codec.LegacyAmino
	appCodec          codec.Codec
	txConfig          client.TxConfig
	interfaceRegistry codectypes.InterfaceRegistry

	// keepers 保存应用运行时需要直接暴露的 Cosmos SDK 标准模块 Keeper。
	// 全部模块的完整声明仍以 app_config 中的模块配置为准。
	AuthKeeper            authkeeper.AccountKeeper
	BankKeeper            bankkeeper.Keeper
	StakingKeeper         *stakingkeeper.Keeper
	SlashingKeeper        slashingkeeper.Keeper
	MintKeeper            mintkeeper.Keeper
	DistrKeeper           distrkeeper.Keeper
	GovKeeper             *govkeeper.Keeper
	UpgradeKeeper         *upgradekeeper.Keeper
	AuthzKeeper           authzkeeper.Keeper
	ConsensusParamsKeeper consensuskeeper.Keeper
	CircuitBreakerKeeper  circuitkeeper.Keeper
	ParamsKeeper          paramskeeper.Keeper //nolint:staticcheck // 保留旧 params 状态装配，待存量链迁移验证后再决定是否移除。

	// ibc keepers 保存 IBC 相关 Keeper，供 IBC 路由和 EVM precompile 复用。
	IBCKeeper           *ibckeeper.Keeper
	ICAControllerKeeper *icacontrollerkeeper.Keeper
	ICAHostKeeper       *icahostkeeper.Keeper
	TransferKeeper      *ibctransferkeeper.Keeper

	// simulation manager 负责 Cosmos SDK 模拟测试中的模块操作和状态解码。
	sm                 *module.SimulationManager
	RegistryKeeper     registrymodulekeeper.Keeper
	RunKeeper          runmodulekeeper.Keeper
	ResourceKeeper     resourcemodulekeeper.Keeper
	OrtokenomicsKeeper ortokenomicsmodulekeeper.Keeper
	clientCtx          client.Context
	pendingTxListeners []evmante.PendingTxListener
	FeeGrantKeeper     feegrantkeeper.Keeper
	FeeMarketKeeper    feemarketkeeper.Keeper
	EVMKeeper          *evmkeeper.Keeper
	Erc20Keeper        erc20keeper.Keeper

	// EVMMempool 保留官方 EVM 交易池，并为新区块订阅增加取消恢复及关闭清理。
	EVMMempool *evmMempool
}

func init() {
	var err error
	clienthelpers.EnvPrefix = Name
	DefaultNodeHome, err = clienthelpers.GetNodeHomeDirectory("." + Name)
	if err != nil {
		panic(err)
	}
}

func AppConfig() depinject.Config {
	return depinject.Configs(
		appConfig,
		// 节点和 CLI 共用公钥注册，例如 EVM Admin 的原生交易与普通钱包多签必须同时可解码。
		depinject.Invoke(evmcryptocodec.RegisterInterfaces),
		depinject.Supply(
			// 提供自定义 ModuleBasic，让 genutil 使用项目固定的消息校验器。
			map[string]module.AppModuleBasic{
				genutiltypes.ModuleName: genutil.NewAppModuleBasic(genutiltypes.DefaultMessageValidator),
			},
		),
	)
}

// New 返回已经完成依赖注入、IBC/EVM 手动挂接和 ante/mempool 配置的 App 实例。
// 学习本项目时可以把它当成链启动主线：
// 先用 depinject 创建基础 Keeper 和模块，再手动补齐 IBC/EVM，最后设置交易校验与 mempool。
func New(
	logger log.Logger,
	db dbm.DB,
	traceStore io.Writer, // 保留项目调用兼容；SDK 0.54 的 AppBuilder 不再接收 trace writer。
	loadLatest bool,
	appOpts servertypes.AppOptions,
	baseAppOptions ...func(*baseapp.BaseApp),
) *App {
	var (
		app        = &App{}
		appBuilder *runtime.AppBuilder

		// 合并 AppConfig 与运行时注入项，形成 depinject 使用的完整配置。
		appConfig = depinject.Configs(
			AppConfig(),
			depinject.Supply(
				appOpts, // 注入应用启动参数。
				logger,  // 注入日志器。

				// 为 App Wiring 中的 IBC 模块提供 IBC Keeper getter。
				// IBC Keeper 此时尚未初始化完成，不能直接传入实例。
				// 传入 getter 后，应用初始化后始终可以取到最新的 IBC Keeper。
				// 等 IBC 支持 App Wiring 后，这段手动适配可以移除。
				app.GetIBCKeeper,

				// 这里可以继续向 DI 容器传入替代配置。
				// 这些配置可用于覆盖部分模块的默认行为。
				// 例如，如果未来不使用 bech32 地址，可在这里注入自定义地址 codec。
				// 可用选项以 Cosmos SDK depinject 文档和模块 wiring 说明为准。
			), depinject.Provide(ProvideMsgEthereumTxCustomGetSigner),
		)
	)

	var appModules map[string]appmodule.AppModule
	if err := depinject.Inject(appConfig,
		&appBuilder,
		&appModules,
		&app.appCodec,
		&app.legacyAmino,
		&app.txConfig,
		&app.interfaceRegistry,
		&app.AuthKeeper,
		&app.BankKeeper,
		&app.StakingKeeper,
		&app.SlashingKeeper,
		&app.MintKeeper,
		&app.DistrKeeper,
		&app.GovKeeper,
		&app.UpgradeKeeper,
		&app.AuthzKeeper,
		&app.ConsensusParamsKeeper,
		&app.CircuitBreakerKeeper,
		&app.ParamsKeeper,
		&app.RegistryKeeper,
		&app.RunKeeper,
		&app.ResourceKeeper, &app.FeeGrantKeeper,
		&app.OrtokenomicsKeeper,
	); err != nil {
		panic(err)
	}
	// depinject 创建 BankKeeper 后立即注册 Origins 发送限制；
	// 这样后续手动挂接的 IBC/EVM keeper 以及所有 MsgSend 路径都会共享同一组 precompile 收款保护。
	app.configureOriginsBankSendRestrictions()

	// 在默认 BaseApp 选项上追加乐观执行配置。
	baseAppOptions = append(baseAppOptions, baseapp.SetOptimisticExecution())

	// 根据 DI 结果构建 runtime App。
	app.App = appBuilder.Build(db, baseAppOptions...)

	// 注册仍需要手动挂接的 legacy 模块。
	if err := app.registerIBCModules(appOpts); err != nil {
		panic(err)
	}

	/****  模块选项  ****/

	// 创建模拟测试管理器，并为确定性模拟指定需要覆盖的模块模拟实现。
	overrideModules := map[string]module.AppModuleSimulation{
		authtypes.ModuleName: auth.NewAppModule(app.appCodec, app.AuthKeeper, authsims.RandomGenesisAccounts, nil),
	}
	if err := app.registerEVMModules(appOpts); err != nil {
		panic(err)
	}

	app.sm = module.NewSimulationManagerFromAppModules(app.ModuleManager.Modules, overrideModules)
	maxGasWanted := cast.ToUint64(appOpts.Get(evmsrvflags.EVMMaxTxGasWanted))
	app.setAnteHandler(app.txConfig, maxGasWanted)

	app.setEVMMempool(appOpts)

	app.sm.RegisterStoreDecoders()

	// 软件升级处理器必须在模块服务/迁移已注册之后、Load 读取可能存在的升级计划之前安装。
	// 否则所有节点到达治理计划高度时会因找不到 handler 停机，Registry v2 Params 也无法原子迁移到 v3。
	app.registerOriginsUpgradeHandlers()
	// 测试链已经运行且无法等待治理投票周期，因此在所有验证节点共同编译的固定高度执行同一迁移。
	// 包装器会先调用 SDK 原有 PreBlocker，保留正常治理升级能力；新链的版本表已经是 v3，迁移天然幂等。
	app.installFullBugRemediationPreBlocker()

	// 自定义 InitChainer 用于在 init genesis 前执行额外逻辑。
	// 对不支持 app wiring 的手动注册模块，这一步是必要的。
	// 这里显式写入模块版本表。
	// upgrade 模块会自动处理模块版本表中的重复项。
	app.SetInitChainer(func(ctx sdk.Context, req *abci.RequestInitChain) (*abci.ResponseInitChain, error) {
		if err := ValidateOriginsRunGenesis(app.appCodec, req.AppStateBytes); err != nil {
			// 授权、Run 与扣费流水必须在任何模块 Genesis 写入前通过完整一致性校验，避免链以损坏账本启动。
			return nil, err
		}
		if err := app.UpgradeKeeper.SetModuleVersionMap(ctx, app.ModuleManager.GetVersionMap()); err != nil {
			return nil, err
		}
		return app.App.InitChainer(ctx, req)
	})

	if err := app.Load(loadLatest); err != nil {
		panic(err)
	}

	// 顺序执行仍需 EVM 官方 runner 修正回执索引；本次不启用 BlockSTM。
	vmrunner.SetRunner(app.BaseApp, txnrunner.NewDefaultRunner(app.txConfig.TxDecoder()))
	if loadLatest {
		// 重启后先从已提交状态恢复 EVM 全局配置，再接受首个 RPC 查询。
		ctx := app.NewContextLegacy(true, cmtproto.Header{Height: app.LastBlockHeight(), ChainID: app.ChainID()})
		app.ModuleManager.Modules[evmtypes.ModuleName].(vm.AppModule).HydrateGlobals(ctx)
	}
	return app
}

// GetSubspace 按模块名返回对应的参数子空间。
func (app *App) GetSubspace(moduleName string) paramstypes.Subspace {
	subspace, _ := app.ParamsKeeper.GetSubspace(moduleName)
	return subspace
}

// LegacyAmino 返回 App 使用的 legacy amino codec。
func (app *App) LegacyAmino() *codec.LegacyAmino {
	return app.legacyAmino
}

// AppCodec 返回 App 使用的主 codec。
func (app *App) AppCodec() codec.Codec {
	return app.appCodec
}

// InterfaceRegistry 返回 App 的接口注册表。
func (app *App) InterfaceRegistry() codectypes.InterfaceRegistry {
	return app.interfaceRegistry
}

// TxConfig 返回 App 的交易编码和签名配置。
func (app *App) TxConfig() client.TxConfig {
	return app.txConfig
}

// GetKey 根据 store key 名称返回对应的 KVStoreKey。
func (app *App) GetKey(storeKey string) *storetypes.KVStoreKey {
	kvStoreKey, ok := app.UnsafeFindStoreKey(storeKey).(*storetypes.KVStoreKey)
	if !ok {
		return nil
	}
	return kvStoreKey
}

// SimulationManager 实现 SimulationApp 接口，返回应用模拟测试管理器。
func (app *App) SimulationManager() *module.SimulationManager {
	return app.sm
}

// RegisterAPIRoutes 把所有应用模块路由注册到传入的 API server。
func (app *App) RegisterAPIRoutes(apiSvr *api.Server, apiConfig config.APIConfig) {
	app.App.RegisterAPIRoutes(apiSvr, apiConfig)
	// 在 app.go 中注册 swagger API，便于其他应用复用或覆盖。
	if err := server.RegisterSwaggerAPI(apiSvr.ClientCtx, apiSvr.Router, apiConfig.Swagger); err != nil {
		panic(err)
	}

	// 注册本应用的 OpenAPI 控制台路由。
	docs.RegisterOpenAPIService(Name, apiSvr.Router)
}

// GetMaccPerms 返回模块账户权限配置的副本。
//
// 注意：该函数仅用于测试，避免测试直接修改全局模块账户权限。
func GetMaccPerms() map[string][]string {
	dup := make(map[string][]string)
	for _, perms := range moduleAccPerms {
		dup[perms.GetAccount()] = perms.GetPermissions()
	}

	return dup
}

// BlockedAddresses 返回应用中禁止接收普通转账的模块账户地址集合。
func BlockedAddresses() map[string]bool {
	result := make(map[string]bool)

	for _, moduleName := range getBlockAccAddrs() {
		// 模拟器接收的是具体账户地址，不是模块账户名；
		// 这里必须和 x/bank wiring 一样把模块名转换成 NewModuleAddress(name)。
		result[authtypes.NewModuleAddress(moduleName).String()] = true
	}
	for _, address := range originsBlockedPrecompileAddresses() {
		// precompile 地址不是模块账户名，不能走 NewModuleAddress；
		// 直接按 20 字节 EVM 地址转换成 Cosmos 地址，防止模拟操作把资金打入固定 precompile。
		result[sdk.AccAddress(address.Bytes()).String()] = true
	}

	return result
}
func (app *App) GetStoreKeysMap() map[string]*storetypes.KVStoreKey {
	storeKeysMap := make(map[string]*storetypes.KVStoreKey)
	for _, storeKey := range app.GetStoreKeys() {
		kvStoreKey, ok := app.UnsafeFindStoreKey(storeKey.Name()).(*storetypes.KVStoreKey)
		if ok {
			storeKeysMap[storeKey.Name()] = kvStoreKey
		}
	}

	return storeKeysMap
}
