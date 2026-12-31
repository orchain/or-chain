package app

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cosmossdk.io/log/v2"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	epochstypes "github.com/cosmos/cosmos-sdk/x/epochs/types"
	ethsecp "github.com/cosmos/evm/crypto/ethsecp256k1"
	erc20types "github.com/cosmos/evm/x/erc20/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

const reservedPrecompile0901 = "0x0000000000000000000000000000000000000901"

func TestGetEVMChainIDUsesOriginsRequirementDefault(t *testing.T) {
	appOpts := simtestutil.AppOptionsMap{flags.FlagChainID: "origins-dev-2"}
	require.Equal(t, uint64(786002), GetEVMChainID(appOpts))
}

func TestGetEVMChainIDUsesMainnetGenesis(t *testing.T) {
	// 部署时已有 Genesis，不能因本地 app.toml 或参数不同改变签名域。
	home := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(home, "config"), 0o700))
	genesis := filepath.Join(home, "config", "genesis.json")
	opts := simtestutil.AppOptionsMap{flags.FlagHome: home, flags.FlagChainID: "origins-dev-2"}
	require.NoError(t, os.WriteFile(genesis, []byte(`{"chain_id":"origins-1"}`), 0o600))
	require.Equal(t, uint64(786001), GetEVMChainID(opts))
	require.NoError(t, os.WriteFile(genesis, []byte(`{"chain_id":"origins-dev-2"}`), 0o600))
	opts[flags.FlagChainID] = "origins-1"
	require.Equal(t, uint64(786002), GetEVMChainID(opts))
}

func TestAppDependencyInjectionUsesRunBankChargePathWithoutCUModule(t *testing.T) {
	testApp := newAppForORGenesisTest()
	require.NotNil(t, testApp)
	require.Contains(t, testApp.ModuleManager.Modules, runtypes.ModuleName)
	require.NotContains(t, testApp.ModuleManager.Modules, "cu")
	require.Contains(t, testApp.GetStoreKeysMap(), runtypes.StoreKey)
	require.NotContains(t, testApp.GetStoreKeysMap(), "cu")
	// 应用未注册 Enterprise 群组模块；普通钱包多签和 EVM Admin 公钥仍须能从网络字节解码。
	require.NotContains(t, testApp.ModuleManager.Modules, "group")
	var groupMessage sdk.Msg
	require.Error(t, testApp.InterfaceRegistry().UnpackAny(&codectypes.Any{TypeUrl: "/cosmos.group.v1.MsgCreateGroup"}, &groupMessage))
	private, err := ethsecp.GenerateKey()
	require.NoError(t, err)
	keys := []cryptotypes.PubKey{
		multisig.NewLegacyAminoPubKey(2, []cryptotypes.PubKey{secp256k1.GenPrivKey().PubKey(), secp256k1.GenPrivKey().PubKey()}),
		private.PubKey(),
	}
	for _, key := range keys {
		packed, err := codectypes.NewAnyWithValue(key)
		require.NoError(t, err)
		wire, err := packed.Marshal()
		require.NoError(t, err)
		var received codectypes.Any
		require.NoError(t, received.Unmarshal(wire))
		var decoded cryptotypes.PubKey
		require.NoError(t, testApp.InterfaceRegistry().UnpackAny(&received, &decoded))
		require.Equal(t, key.Bytes(), decoded.Bytes())
	}
	// Tokenomics 已逐区块按共识时间计算，192 秒只是公式参考单位；
	// x/epochs 没有任何调用方，继续注册只会增加 Genesis、Store 和升级维护面。
	require.NotContains(t, testApp.ModuleManager.Modules, epochstypes.ModuleName)
	require.NotContains(t, testApp.GetStoreKeysMap(), epochstypes.StoreKey)

	// 官方 Governance precompile 必须在交给 EVM Keeper 前包上平台执行器保护层；
	// 只测试纯 helper 不能证明生产 static-precompile map 实际使用了该 guard。
	evmParams := evmtypes.DefaultParams()
	govAddress := common.HexToAddress(evmtypes.GovPrecompileAddress)
	govInstance, found, err := testApp.EVMKeeper.GetStaticPrecompileInstance(&evmParams, govAddress)
	require.NoError(t, err)
	require.True(t, found)
	require.IsType(t, &platformExecutorGovPrecompileGuard{}, govInstance)

	// Cosmos EVM 的 chainConfig 在单个测试进程只能初始化一次，因此复用本用例的 App 验证跨模块 Genesis。
	genesis := testApp.DefaultGenesis()
	// App 默认值只是一份不含部署身份的模板；测试必须模拟初始化命令显式注入两个 Operator。
	require.NoError(t, ConfigureOriginsOperatorGenesis(
		testApp.AppCodec(),
		genesis,
		appAnteTestRunOperator(t),
		appAnteTestResourceOperator(t),
	))
	creator := sdk.AccAddress(bytesRepeatForAppTest(1)).String()
	payee := sdk.AccAddress(bytesRepeatForAppTest(2)).String()

	var runGenesis runtypes.GenesisState
	testApp.AppCodec().MustUnmarshalJSON(genesis[runtypes.ModuleName], &runGenesis)
	runGenesis.Authorizations = []runtypes.RunSpendAuthorization{{
		AuthorizationId: 1, Owner: creator,
		SpendLimitUor: sdk.NewInt64Coin(amount.BaseDenom, 100), SpentUor: amount.ZeroUORCoin(),
		CreatedAt: 1, UpdatedAt: 1, ExpiresAt: 1_000,
	}}
	runGenesis.CurrentAuthorizations = []runtypes.CurrentRunAuthorization{{Owner: creator, AuthorizationId: 1}}
	runGenesis.Runs = []runtypes.Run{{
		RunId: 1, AuthorizationId: 1, Creator: creator, Payee: payee, RunType: runtypes.RunTypeAgent, TargetId: 1,
		InputHash: "input-hash", InputUri: "ipfs://input", PriceUor: sdk.NewInt64Coin(amount.BaseDenom, 10),
		ChargedUor: amount.ZeroUORCoin(),
		Status:     runtypes.RunStatusPending, BillingMode: "fixed", BaseUor: amount.ZeroUORCoin(),
		InputTokenRateUor: amount.ZeroUORCoin(), OutputTokenRateUor: amount.ZeroUORCoin(),
		// Genesis Run 也必须携带创建时固化的绝对过期时间，且 expires_at 必须严格晚于 created_at。
		CreatedAt: 1, UpdatedAt: 1, ExpiresAt: 1_001,
	}}
	runGenesis.NextRunId = 2
	runGenesis.NextAuthorizationId = 2
	genesis[runtypes.ModuleName] = testApp.AppCodec().MustMarshalJSON(&runGenesis)
	validBytes, err := json.Marshal(genesis)
	require.NoError(t, err)
	// Run 不再声明托管负债，即使模块账户没有 OR，只要授权、Run 与流水账务自洽就能启动。
	require.NoError(t, ValidateOriginsRunGenesis(testApp.AppCodec(), validBytes))

	runGenesis.Runs[0].AuthorizationId = 9
	genesis[runtypes.ModuleName] = testApp.AppCodec().MustMarshalJSON(&runGenesis)
	invalidBytes, err := json.Marshal(genesis)
	require.NoError(t, err)
	require.ErrorContains(t, ValidateOriginsRunGenesis(testApp.AppCodec(), invalidBytes), "missing authorization")

	// Cosmos EVM 的自定义 signer 提取由应用依赖注入提供，纯假 Tx 无法证明真实 RLP 交易会暴露正确 signer。
	// 这里复用本用例唯一的 App 实例构造一笔真实签名的 Run 事实回写，避免重复初始化进程级 EVM chainConfig。
	t.Run("真实签名 EVM 事实回写通过平台执行器 Ante 白名单", func(t *testing.T) {
		privateKey, err := appAnteTestRunKey()
		require.NoError(t, err)
		executorAddress := crypto.PubkeyToAddress(privateKey.PublicKey)
		configuredExecutorBytes, err := sdk.GetFromBech32(appAnteTestRunOperator(t), AccountAddressPrefix)
		require.NoError(t, err)
		require.Equal(t, executorAddress.Bytes(), configuredExecutorBytes, "真实签名地址必须与测试注入的 Run 执行器一致")

		calldata, err := originsprecompile.RunABI.Pack(
			"updateRunStatus",
			uint64(1),
			runtypes.RunStatusRunning,
		)
		require.NoError(t, err)
		runPrecompileAddress := originsprecompile.RunAddress
		chainID := new(big.Int).SetUint64(786002)
		ethereumSigner := gethtypes.LatestSignerForChainID(chainID)
		signedEthereumTx, err := gethtypes.SignNewTx(privateKey, ethereumSigner, &gethtypes.LegacyTx{
			Nonce:    0,
			GasPrice: big.NewInt(1_000_000_000),
			Gas:      200_000,
			To:       &runPrecompileAddress,
			Value:    big.NewInt(0),
			Data:     calldata,
		})
		require.NoError(t, err)

		evmMessage := &evmtypes.MsgEthereumTx{}
		require.NoError(t, evmMessage.FromSignedEthereumTx(signedEthereumTx, ethereumSigner))
		cosmosTx, err := evmMessage.BuildTx(testApp.TxConfig().NewTxBuilder(), amount.BaseDenom)
		require.NoError(t, err)

		extractedSigners, err := cosmosTx.GetSigners()
		require.NoError(t, err)
		require.Equal(t, [][]byte{executorAddress.Bytes()}, extractedSigners)

		calledNext := false
		handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		})
		_, err = handler(sdk.Context{}, cosmosTx, false)
		require.NoError(t, err)
		require.True(t, calledNext)
	})
}

func TestOriginsDenomMetadataMatchesEVMRequirement(t *testing.T) {
	metadata := OriginsDenomMetadata()
	require.Equal(t, amount.BaseDenom, metadata.Base)
	require.Equal(t, amount.DisplayDenom, metadata.Display)
	require.Equal(t, "OR", metadata.Symbol)
	require.Len(t, metadata.DenomUnits, 2)
	require.Equal(t, amount.BaseDenom, metadata.DenomUnits[0].Denom)
	require.Equal(t, uint32(0), metadata.DenomUnits[0].Exponent)
	require.Equal(t, amount.DisplayDenom, metadata.DenomUnits[1].Denom)
	require.Equal(t, uint32(BaseDenomUnit), metadata.DenomUnits[1].Exponent)
}

func TestEVMDefaultCoinInfoMatchesOriginsDenomMetadata(t *testing.T) {
	coinInfo := OriginsEVMCoinInfo()
	require.Equal(t, amount.BaseDenom, coinInfo.Denom)
	require.Equal(t, amount.BaseDenom, coinInfo.ExtendedDenom)
	require.Equal(t, amount.DisplayDenom, coinInfo.DisplayDenom)
	require.Equal(t, uint32(BaseDenomUnit), coinInfo.Decimals)
}

func TestRunDirectPaymentDoesNotRegisterModuleAccount(t *testing.T) {
	permissions := GetMaccPerms()
	// Run 费用由 creator 直接支付给创建时锁定的 payee，不需要 Auth 创建模块账户；
	// 这里从应用装配层锁定该边界，避免后续重构重新引入无业务用途的中转账户。
	require.NotContains(t, permissions, runtypes.ModuleName)

	// 删除 Run 模块账户不能误删 Cosmos EVM 官方资产模块所需的铸销权限。
	require.Contains(t, permissions[evmtypes.ModuleName], authtypes.Minter)
	require.Contains(t, permissions[erc20types.ModuleName], authtypes.Burner)
}

func TestFeeCollectorHasBurnerPermission(t *testing.T) {
	permissions := GetMaccPerms()

	// Tokenomics 在每个 BeginBlock 销毁上一块净 uor Gas 费的 80%，因此手续费账户仍需销毁权限。
	require.Contains(t, permissions[authtypes.FeeCollectorName], authtypes.Burner)
}

// TestResourceEscrowRegistersBlockedModuleAccountWithoutPrivileges 验证 Resource 托管账户的应用装配边界：
// 该账户只负责保管租约预付款，不获得 mint、burn 等资产权限；同时继续列入 Bank blocked addresses，
// 防止用户通过普通 MsgSend 绕过租约状态机直接转入资金。Registry 与 Run 不托管租约资金，因此不注册模块账户。
func TestResourceEscrowRegistersBlockedModuleAccountWithoutPrivileges(t *testing.T) {
	permissions := GetMaccPerms()

	require.Contains(t, permissions, resourcetypes.ModuleName)
	require.Empty(t, permissions[resourcetypes.ModuleName])
	require.NotContains(t, permissions, runtypes.ModuleName)
	require.NotContains(t, permissions, registrytypes.ModuleName)

	resourceAddress := authtypes.NewModuleAddress(resourcetypes.ModuleName).String()
	require.True(t, BlockedAddresses()[resourceAddress])
}

func TestOriginsBusinessPrecompileSetExcludesReserved0901(t *testing.T) {
	expected := []common.Address{
		originsprecompile.RegistryAddress,
		originsprecompile.RunAddress,
		originsprecompile.ResourceAddress,
		// 管理地址必须纳入新链默认激活集合和收款保护。
		common.HexToAddress("0x0904"),
	}
	require.Equal(t, expected, originsprecompile.BusinessPrecompileAddresses)
	require.NotContains(t, originsprecompile.BusinessPrecompileAddresses, common.HexToAddress(reservedPrecompile0901))
	require.NotContains(t, evmtypes.DefaultStaticPrecompiles, reservedPrecompile0901)
	for _, address := range expected {
		require.Contains(t, evmtypes.DefaultStaticPrecompiles, address.Hex())
	}
}

func TestEnsureOriginsBusinessPrecompileAddressesDeduplicatesAddressCase(t *testing.T) {
	upperRegistry := strings.ToUpper(originsprecompile.RegistryPrecompileAddress)
	updated := EnsureOriginsBusinessPrecompileAddresses([]string{upperRegistry, reservedPrecompile0901})
	registryCount := 0
	for _, activeAddress := range updated {
		if common.IsHexAddress(activeAddress) && common.HexToAddress(activeAddress) == originsprecompile.RegistryAddress {
			registryCount++
		}
	}
	require.Equal(t, 1, registryCount)
	// 0901 不是业务 precompile，但显式外部配置仍原样保留；默认集合不会主动激活它。
	require.True(t, slices.Contains(updated, reservedPrecompile0901))
}

func TestBlockedAddressesProtectThreeBusinessModulesAndPrecompiles(t *testing.T) {
	moduleNames := getBlockAccAddrs()
	for _, moduleName := range []string{registrytypes.ModuleName, runtypes.ModuleName, resourcetypes.ModuleName} {
		// Resource 的确定性模块地址承接租约托管资金；Registry、Run 虽不注册资金模块账户，
		// 其确定性地址同样没有私钥。三者都加入 Bank blocked addresses，避免用户误转 OR 或绕过业务状态机。
		require.Contains(t, moduleNames, moduleName)
		require.Equal(t, 1, countStringForAppTest(moduleNames, moduleName))
	}
	require.NotContains(t, moduleNames, "cu")

	blocked := BlockedAddresses()
	for _, moduleName := range []string{registrytypes.ModuleName, runtypes.ModuleName, resourcetypes.ModuleName} {
		require.True(t, blocked[authtypes.NewModuleAddress(moduleName).String()])
	}
	for _, address := range originsprecompile.BusinessPrecompileAddresses {
		require.True(t, blocked[sdk.AccAddress(address.Bytes()).String()])
	}
}

func TestBusinessABIMonetaryInputsUseUint256(t *testing.T) {
	requireABIUint256(t, originsprecompile.RegistryABI.Methods["registerAgent"].Inputs[4])
	requireABIUint256(t, originsprecompile.RegistryABI.Methods["registerAgent"].Inputs[7])
	// Agent ABI 已删除每次 Run 预算字段，只保留固定价与两种 token 费率金额。
	require.Len(t, originsprecompile.RegistryABI.Methods["registerAgent"].Inputs, 11)
	requireABIUint256(t, originsprecompile.RegistryABI.Methods["registerWorkflow"].Inputs[2])
	// Resource ABI 在资源规格后新增 payoutAddress，因此注册方法的月价、年价分别位于索引 4、5；
	// 更新方法还以前置 resourceId 开头，对应金额索引为 5、6。这里显式跳过 address，避免把收款地址误判为 uint256 金额。
	requireABIUint256(t, originsprecompile.ResourceABI.Methods["registerResource"].Inputs[4])
	requireABIUint256(t, originsprecompile.ResourceABI.Methods["registerResource"].Inputs[5])
	requireABIUint256(t, originsprecompile.ResourceABI.Methods["updateResource"].Inputs[5])
	requireABIUint256(t, originsprecompile.ResourceABI.Methods["updateResource"].Inputs[6])
	// LeaseCreated 发布创建时固化的总价快照；金额必须保持 uint256，月/年周期和数量则使用明确业务类型。
	leaseCreated := originsprecompile.ResourceABI.Events["LeaseCreated"]
	require.Len(t, leaseCreated.Inputs, 7)
	require.True(t, leaseCreated.Inputs[0].Indexed)
	require.True(t, leaseCreated.Inputs[1].Indexed)
	require.True(t, leaseCreated.Inputs[2].Indexed)
	requireABIUint256(t, leaseCreated.Inputs[5])
	runCreated := originsprecompile.RunABI.Events["RunCreated"]
	require.Len(t, runCreated.Inputs, 12)
	require.True(t, runCreated.Inputs[0].Indexed)
	require.True(t, runCreated.Inputs[1].Indexed)
	require.True(t, runCreated.Inputs[2].Indexed)
	// RunCreated 只发布授权与不可变计费快照，不再包含预存或托管金额。
	for _, index := range []int{6, 8, 9, 10} {
		requireABIUint256(t, runCreated.Inputs[index])
	}
	runUsageCharged := originsprecompile.RunABI.Events["RunUsageCharged"]
	require.Len(t, runUsageCharged.Inputs, 10)
	require.True(t, runUsageCharged.Inputs[0].Indexed)
	require.True(t, runUsageCharged.Inputs[1].Indexed)
	require.True(t, runUsageCharged.Inputs[2].Indexed)
	// 单次增量、Run 累计和授权累计都必须保持 uint256，避免 OR 基础单位收窄溢出。
	for _, index := range []int{5, 6, 7} {
		requireABIUint256(t, runUsageCharged.Inputs[index])
	}
}

func TestEnsureOriginsDenomMetadataReplacesExistingUOR(t *testing.T) {
	updated := EnsureOriginsDenomMetadata([]banktypes.Metadata{{Base: amount.BaseDenom, Display: "legacy"}})
	require.Len(t, updated, 1)
	require.Equal(t, amount.DisplayDenom, updated[0].Display)
}

func requireABIUint256(t *testing.T, argument abi.Argument) {
	t.Helper()
	require.Equal(t, abi.UintTy, argument.Type.T)
	require.Equal(t, 256, argument.Type.Size)
}

func countStringForAppTest(values []string, target string) int {
	count := 0
	for _, value := range values {
		if value == target {
			count++
		}
	}
	return count
}

var (
	orGenesisTestAppOnce sync.Once
	orGenesisTestApp     *App
)

func newAppForORGenesisTest() *App {
	// Cosmos EVM 的 chain config 是进程级不可变单例；同一测试二进制重复构造 Keeper 会被上游主动拒绝。
	// 这些 App 装配测试只读取根状态或创建未提交的独立 cache context，因此安全复用一个内存 App。
	orGenesisTestAppOnce.Do(func() {
		// 装配测试不执行 InitChain；先显式设置测试币种，生产节点仍由 Genesis/重启 HydrateGlobals 读取链上币种。
		if err := evmtypes.NewEVMConfigurator().WithEVMCoinInfo(OriginsEVMCoinInfo()).Configure(); err != nil {
			panic(err)
		}
		orGenesisTestApp = New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, simtestutil.AppOptionsMap{}, baseapp.SetChainID(SimAppChainID))
	})
	return orGenesisTestApp
}

func bytesRepeatForAppTest(seed byte) []byte {
	value := make([]byte, 20)
	for index := range value {
		value[index] = seed
	}
	return value
}
