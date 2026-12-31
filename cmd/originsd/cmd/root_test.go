package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	clienthelpers "cosmossdk.io/client/v2/helpers"
	sdkmath "cosmossdk.io/math"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdkcrypto "github.com/cosmos/cosmos-sdk/crypto"
	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/evm/crypto/ethsecp256k1"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	ortokenomicstypes "orchain/x/ortokenomics/types"
)

func TestNewRootCmdDoesNotPanic(t *testing.T) {
	// 自定义模块通过 depinject 注入到 CLI 根命令。
	// 这个测试锁住启动入口，避免空接口类型依赖导致 NewRootCmd 阶段直接 panic。
	require.NotPanics(t, func() {
		_ = NewRootCmd()
	})
}

// CLI 帮助会随节点二进制发布，示例不应要求用户在命令行中输入验证者私钥。
func TestInPlaceTestnetHelpOmitsValidatorPrivateKey(t *testing.T) {
	cmd := NewInPlaceTestnetCmd()
	var help strings.Builder
	cmd.SetOut(&help)
	cmd.SetArgs([]string{"--help"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, help.String(), "--accounts-to-fund")
	if strings.Contains(help.String(), "--validator-privkey") {
		t.Fatal("remove private key arguments from the public help example")
	}
}

func TestCLIKeyringDecodesExportedEthereumPrivateKey(t *testing.T) {
	// 临时钱包走上游导出命令使用的旧版加密和解码逻辑，任何失败都只报告阶段。
	key, err := ethsecp256k1.GenerateKey()
	require.NoError(t, err)
	armor := sdkcrypto.EncryptArmorPrivKey(key, "temp-test-password", key.Type())
	decoded, algorithm, err := sdkcrypto.UnarmorDecryptPrivKey(armor, "temp-test-password")
	if err != nil {
		// 旧版解码错误可能携带密钥原文，禁止将错误对象输出到测试日志。
		t.Fatal("CLI 无法解码临时 EVM 钱包的导出密钥")
	}
	require.Equal(t, ethsecp256k1.KeyType, algorithm)
	require.True(t, key.Equals(decoded), "导出后应得到同一把临时密钥")
}

func TestInitCommandWritesOriginsGenesisDefaults(t *testing.T) {
	home := t.TempDir()
	rootCmd := NewRootCmd()
	rootCmd.SetArgs([]string{
		"init",
		"validator",
		"--chain-id",
		"origins-dev-2",
		"--home",
		home,
	})

	require.NoError(t, rootCmd.Execute())

	var genesis struct {
		AppState map[string]json.RawMessage `json:"app_state"`
	}
	genesisPath := filepath.Join(home, "config", "genesis.json")
	genesisBytes := mustReadFileForTest(t, genesisPath)
	require.NoError(t, json.Unmarshal(genesisBytes, &genesis))

	var bankGenesis banktypes.GenesisState
	require.NoError(t, json.Unmarshal(genesis.AppState[banktypes.ModuleName], &bankGenesis))

	var metadata banktypes.Metadata
	for _, candidate := range bankGenesis.DenomMetadata {
		if candidate.Base == amount.BaseDenom {
			metadata = candidate
			break
		}
	}
	// originsd init 走 ModuleBasicManager 默认 genesis；这里锁住 CLI 初始化路径，
	// 防止真实节点启动时因为缺少 uor denom metadata 在 EVM InitGenesis 阶段 panic。
	require.Equal(t, amount.BaseDenom, metadata.Base)
	require.Equal(t, "orx", metadata.Display)
	require.Equal(t, "OR", metadata.Symbol)
	require.NoError(t, metadata.Validate())

	var evmGenesis struct {
		Params struct {
			ActiveStaticPrecompiles []string `json:"active_static_precompiles"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(genesis.AppState["evm"], &evmGenesis))
	for _, address := range originsprecompile.BusinessPrecompileAddresses {
		// 业务 precompile 必须在新初始化 genesis 中直接激活，避免验收环境还要手动改 genesis。
		require.True(t, slices.Contains(evmGenesis.Params.ActiveStaticPrecompiles, address.Hex()), address.Hex())
	}
	requireOriginsFeeMarketGenesis(t, genesis.AppState)
	requireOriginsStakingGenesis(t, genesis.AppState)
	// 普通 init 的顶层 consensus.params 不在 app_state 中，必须由命令包装器单独校准并保留 Ed25519 类型。
	appGenesis, err := genutiltypes.AppGenesisFromFile(genesisPath)
	require.NoError(t, err)
	require.NotNil(t, appGenesis.Consensus.Params)
	require.Equal(t, int64(1_000_000), appGenesis.Consensus.Params.Evidence.MaxAgeNumBlocks)
	require.Equal(t, []string{cmttypes.ABCIPubKeyTypeEd25519}, appGenesis.Consensus.Params.Validator.PubKeyTypes)
}

func TestMultiNodeInitializesFreshOriginsEVMConfigWithoutPanic(t *testing.T) {
	outputDir := t.TempDir()
	runOperator := multiNodeTestOperator(t, 0x51)
	resourceOperator := multiNodeTestOperator(t, 0x52)
	tokenomicsAdmin := multiNodeTestOperator(t, 0x53)
	rootCmd := NewRootCmd()
	rootCmd.SetArgs([]string{
		"multi-node",
		"--v",
		"1",
		"--output-dir",
		outputDir,
		"--chain-id",
		"origins-dev-2",
		"--validators-stake-amount",
		"2048000000000000000000000",
		"--validators-min-self-delegation",
		"1024000000000000000000000",
		"--validators-account-amount",
		"4096000000000000000000000",
		"--minimum-gas-prices",
		"1000000000uor",
		"--run-operator",
		runOperator,
		"--resource-operator",
		resourceOperator,
		"--tokenomics-admin",
		tokenomicsAdmin,
	})

	var executeErr error
	// Docker 新卷会直接执行 multi-node；这里必须覆盖真正的首次初始化路径，
	// 防止 Cosmos EVM app.toml 模板收到基础 SDK 配置后因缺少 EVM 字段而 panic。
	require.NotPanics(t, func() {
		executeErr = svrcmd.Execute(rootCmd, clienthelpers.EnvPrefix, filepath.Join(outputDir, "command-home"))
	})
	require.NoError(t, executeErr)

	appConfig := string(mustReadFileForTest(t, filepath.Join(outputDir, "validator0", "config", "app.toml")))
	require.True(t, strings.Contains(appConfig, "[evm]"))
	require.True(t, strings.Contains(appConfig, "evm-chain-id = 786002"))

	var genesis struct {
		AppState map[string]json.RawMessage `json:"app_state"`
	}
	genesisPath := filepath.Join(outputDir, "validator0", "config", "genesis.json")
	genesisBytes := mustReadFileForTest(t, genesisPath)
	require.NoError(t, json.Unmarshal(genesisBytes, &genesis))
	requireOriginsFeeMarketGenesis(t, genesis.AppState)
	requireOriginsStakingGenesis(t, genesis.AppState)
	var runGenesis struct {
		Params struct {
			DefaultRunOperator string `json:"default_run_operator"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(genesis.AppState["run"], &runGenesis))
	require.Equal(t, runOperator, runGenesis.Params.DefaultRunOperator)
	var resourceGenesis struct {
		Params struct {
			DefaultResourceOperator string `json:"default_resource_operator"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(genesis.AppState["resource"], &resourceGenesis))
	require.Equal(t, resourceOperator, resourceGenesis.Params.DefaultResourceOperator)
	var tokenomicsGenesis struct {
		Admin string `json:"admin"`
	}
	require.NoError(t, json.Unmarshal(genesis.AppState["ortokenomics"], &tokenomicsGenesis))
	require.Equal(t, tokenomicsAdmin, tokenomicsGenesis.Admin, "Tokenomics Admin 必须来自独立旗标，不能隐式复用 Run Operator")
	genesisText := string(genesisBytes)
	// 最终 app_state.genutil.gen_txs 必须同时保留实际 2,048,000 OR 质押和
	// 独立 1,024,000 OR 最低声明；只检查解析器不足以证明 gentx 真实写入了正确字段。
	require.Contains(t, genesisText, `"min_self_delegation": "1024000000000000000000000"`)
	require.Contains(t, genesisText, `"amount": "2048000000000000000000000"`)
	// multi-node 最终还会收集 gentx 并重写 Genesis；断言最终文件而不是中间文件，防止共识参数在收集阶段丢失。
	appGenesis, err := genutiltypes.AppGenesisFromFile(genesisPath)
	require.NoError(t, err)
	require.NotNil(t, appGenesis.Consensus.Params)
	require.Equal(t, int64(1_000_000), appGenesis.Consensus.Params.Evidence.MaxAgeNumBlocks)
	require.Equal(t, []string{cmttypes.ABCIPubKeyTypeEd25519}, appGenesis.Consensus.Params.Validator.PubKeyTypes)
}

// requireOriginsStakingGenesis 同时检查普通 init 与 multi-node 最终文件，
// 防止经济模块已是 24 小时、标准 staking 却仍输出 SDK 默认的 21 天。
func requireOriginsStakingGenesis(t *testing.T, appState map[string]json.RawMessage) {
	t.Helper()
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	var stakingGenesis stakingtypes.GenesisState
	var tokenomicsGenesis ortokenomicstypes.GenesisState
	require.NoError(t, cdc.UnmarshalJSON(appState[stakingtypes.ModuleName], &stakingGenesis))
	require.NoError(t, cdc.UnmarshalJSON(appState[ortokenomicstypes.ModuleName], &tokenomicsGenesis))
	require.Equal(t, 24*time.Hour, stakingGenesis.Params.UnbondingTime)
	require.Equal(t, uint64(86_400), tokenomicsGenesis.Params.UnbondingSeconds)
	require.Equal(t, "0.300000000000000000", tokenomicsGenesis.Params.CommissionDefault)
	require.Equal(t, "0.100000000000000000", stakingGenesis.Params.MinCommissionRate.String())
}

func requireOriginsFeeMarketGenesis(t *testing.T, appState map[string]json.RawMessage) {
	t.Helper()

	var feeGenesis feemarkettypes.GenesisState
	// Genesis 使用 protobuf JSON 编码，其中 int64 会序列化为字符串；
	// 必须通过 Cosmos Proto codec 解析，不能用标准 encoding/json 直接还原 Params。
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	require.NoError(t, cdc.UnmarshalJSON(appState[feemarkettypes.ModuleName], &feeGenesis))
	oneGwei := sdkmath.LegacyNewDec(1_000_000_000)
	// init 与 multi-node 都必须写入相同的链上费用下限；
	// 仅修改 app.toml 的 minimum-gas-prices 无法阻止 London 模式下的零 Gas Price 交易。
	require.True(t, feeGenesis.Params.BaseFee.Equal(oneGwei))
	require.True(t, feeGenesis.Params.MinGasPrice.Equal(oneGwei))
	require.Equal(t, uint32(80), feeGenesis.Params.BaseFeeChangeDenominator)
	require.NoError(t, feeGenesis.Params.Validate())
}

func mustReadFileForTest(t *testing.T, path string) []byte {
	t.Helper()

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return content
}

// 普通 gentx 也必须使用项目默认值，且部署者显式传入 20% 时仍按其选择生成交易。
func TestGentxCommissionDefaultsAndExplicitOverride(t *testing.T) {
	root := NewRootCmd()
	gentx, _, err := root.Find([]string{"genesis", "gentx"})
	require.NoError(t, err)
	for name, expected := range map[string]string{
		"commission-rate":            "0.300000000000000000",
		"commission-max-rate":        "0.300000000000000000",
		"commission-max-change-rate": "0.020000000000000000",
	} {
		flag := gentx.Flags().Lookup(name)
		require.NotNil(t, flag)
		require.Equal(t, expected, flag.DefValue)
		require.Equal(t, expected, flag.Value.String())
		require.False(t, flag.Changed)
	}
	require.NoError(t, gentx.ParseFlags([]string{"--commission-rate=0.20"}))
	rate, err := gentx.Flags().GetString("commission-rate")
	require.NoError(t, err)
	require.Equal(t, "0.20", rate)
}
