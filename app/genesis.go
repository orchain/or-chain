package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	sdkmath "cosmossdk.io/math"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/codec"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	icacontrollertypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/controller/types"
	icagenesistypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/genesis/types"
	icahosttypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/host/types"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"
	"github.com/ethereum/go-ethereum/common"

	"orchain/internal/amount"
	"orchain/internal/chainprofile"
	originsprecompile "orchain/precompiles/origins"
	ortokenomicstypes "orchain/x/ortokenomics/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

// GenesisState 用模块名到原始 JSON 的映射表示整条链的 genesis 状态。
// 模块名用于判断每段 genesis 信息应该交给哪个模块处理。
// 默认 genesis 由 ModuleBasicManager 从各个 BasicModule 中收集并填充。
type GenesisState map[string]json.RawMessage

// ConfigureOriginsTokenomicsAdminGenesis 把部署方明确提供的 Admin Wallet 写入 Tokenomics Genesis。
func ConfigureOriginsTokenomicsAdminGenesis(cdc codec.JSONCodec, genesis GenesisState, admin string) error {
	if cdc == nil || genesis == nil {
		return fmt.Errorf("tokenomics genesis configuration is missing")
	}
	raw, ok := genesis[ortokenomicstypes.ModuleName]
	if !ok || len(raw) == 0 {
		return fmt.Errorf("tokenomics genesis is missing")
	}
	accountCodec := addresscodec.NewBech32Codec(AccountAddressPrefix)
	adminBytes, err := accountCodec.StringToBytes(admin)
	if err != nil || len(adminBytes) != 20 || bytes.Equal(adminBytes, make([]byte, 20)) {
		return fmt.Errorf("tokenomics admin must be a non-zero 20-byte origins address")
	}
	canonicalAdmin, err := accountCodec.BytesToString(adminBytes)
	if err != nil || canonicalAdmin != admin {
		return fmt.Errorf("tokenomics admin must use canonical origins address form")
	}
	var state ortokenomicstypes.GenesisState
	if err := cdc.UnmarshalJSON(raw, &state); err != nil {
		return fmt.Errorf("decode tokenomics genesis: %w", err)
	}
	state.Admin = admin
	if err := state.Validate(); err != nil {
		return fmt.Errorf("invalid tokenomics genesis: %w", err)
	}
	encoded, err := cdc.MarshalJSON(&state)
	if err != nil {
		return fmt.Errorf("encode tokenomics genesis: %w", err)
	}
	genesis[ortokenomicstypes.ModuleName] = encoded
	return nil
}

// ConfigureOriginsOperatorGenesis 把部署方显式提供的两个 Operator 写入业务模块 Genesis。
// 函数先在局部变量中完成解码、完整校验和编码，只有两边都成功后才提交到 map，
// 避免 Resource 配置失败时留下 Run 已更新的半配置 Genesis。
func ConfigureOriginsOperatorGenesis(
	cdc codec.JSONCodec,
	genesis GenesisState,
	runOperator string,
	resourceOperator string,
) error {
	if cdc == nil {
		return fmt.Errorf("genesis operator codec is not configured")
	}
	if genesis == nil {
		return fmt.Errorf("app genesis is not configured")
	}
	runRaw, ok := genesis[runtypes.ModuleName]
	if !ok || len(runRaw) == 0 {
		return fmt.Errorf("run genesis is missing")
	}
	resourceRaw, ok := genesis[resourcetypes.ModuleName]
	if !ok || len(resourceRaw) == 0 {
		return fmt.Errorf("resource genesis is missing")
	}

	var runGenesis runtypes.GenesisState
	if err := cdc.UnmarshalJSON(runRaw, &runGenesis); err != nil {
		return fmt.Errorf("decode run genesis: %w", err)
	}
	var resourceGenesis resourcetypes.GenesisState
	if err := cdc.UnmarshalJSON(resourceRaw, &resourceGenesis); err != nil {
		return fmt.Errorf("decode resource genesis: %w", err)
	}

	runGenesis.Params.DefaultRunOperator = runOperator
	resourceGenesis.Params.DefaultResourceOperator = resourceOperator
	if err := runGenesis.Validate(); err != nil {
		return fmt.Errorf("invalid run genesis: %w", err)
	}
	if err := resourceGenesis.Validate(); err != nil {
		return fmt.Errorf("invalid resource genesis: %w", err)
	}

	encodedRun, err := cdc.MarshalJSON(&runGenesis)
	if err != nil {
		return fmt.Errorf("encode run genesis: %w", err)
	}
	encodedResource, err := cdc.MarshalJSON(&resourceGenesis)
	if err != nil {
		return fmt.Errorf("encode resource genesis: %w", err)
	}

	// 两份最终字节都已生成后再一起写回，保证调用者不会观察到单模块成功的中间状态。
	genesis[runtypes.ModuleName] = encodedRun
	genesis[resourcetypes.ModuleName] = encodedResource
	return nil
}

// DefaultEVMGasPrice 是 Origins EVM 创世时统一使用的 1 gwei 费用基准。
// uor 使用 18 位精度，因此该数值与以太坊生态常用的 1 gwei 定价保持一致。
var DefaultEVMGasPrice = sdkmath.LegacyNewDec(1_000_000_000)

// DefaultGenesis 返回应用默认 genesis，并显式补齐 Origins 业务 precompile 激活集合。
func (app *App) DefaultGenesis() GenesisState {
	genesis := app.App.DefaultGenesis()
	EnsureOriginsDefaultGenesis(app.appCodec, genesis)
	return genesis
}

// ValidateOriginsRunGenesis 在 InitChain 写入状态前校验完整的授权、Run 与扣费流水快照。
func ValidateOriginsRunGenesis(cdc codec.JSONCodec, appStateBytes []byte) error {
	var genesis GenesisState
	if err := json.Unmarshal(appStateBytes, &genesis); err != nil {
		return fmt.Errorf("decode app genesis for run validation: %w", err)
	}

	var runGenesis runtypes.GenesisState
	if err := cdc.UnmarshalJSON(genesis[runtypes.ModuleName], &runGenesis); err != nil {
		return fmt.Errorf("decode run genesis: %w", err)
	}
	if err := runGenesis.Validate(); err != nil {
		return fmt.Errorf("invalid run genesis: %w", err)
	}
	// x/bank 是唯一 OR 余额账本，Run 不注册也不依赖资金模块账户；
	// 每笔消费都从 creator 直接支付给 payee，因此 Genesis 不读取或要求 Run 地址持有 OR。
	return nil
}

// EnsureOriginsDefaultGenesis 把 Origins 项目的固定 genesis 默认值补到模块默认 genesis 中。
// 该函数同时服务 App.DefaultGenesis 和 originsd init，避免不同初始化入口生成不一致的 genesis。
// 新增默认参数时应优先放在对应业务模块 DefaultGenesis；只有跨模块固定值才放在这里统一补齐。
func EnsureOriginsDefaultGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	EnsureOriginsBankGenesis(cdc, genesis)
	EnsureOriginsEVMGenesis(cdc, genesis)
	EnsureOriginsMintGenesis(cdc, genesis)
	EnsureOriginsStakingGenesis(cdc, genesis)
	EnsureOriginsDistributionGenesis(cdc, genesis)
	EnsureOriginsSlashingGenesis(cdc, genesis)
	EnsureOriginsFeeMarketGenesis(cdc, genesis)
	EnsureOriginsICAGenesis(cdc, genesis)
}

// EnsureOriginsStakingGenesis 在创世状态中设置验证者准入和退出参数。
func EnsureOriginsStakingGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var state stakingtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[stakingtypes.ModuleName], &state)
	state.Params.MaxValidators = 1_000
	// 与 Tokenomics 共用默认值，避免创世文件显示的等待时间和 InitGenesis 实际写入值不一致。
	state.Params.UnbondingTime = time.Duration(ortokenomicstypes.DefaultParams().UnbondingSeconds) * time.Second
	state.Params.MinCommissionRate = sdkmath.LegacyMustNewDecFromStr("0.10")
	genesis[stakingtypes.ModuleName] = cdc.MustMarshalJSON(&state)
}

// EnsureOriginsDistributionGenesis 把 Tokenomics 新增发行全部留给 Validator / Delegator 分配。
// 交易 Gas 的 80% 在 Distribution 执行前销毁，20% 由 Tokenomics 单独筛选超级节点并计入标准奖励账本。
// 本块增发奖励仍按原规则分配给全体有效节点；两类奖励均复用 SDK 佣金和提现，不额外扣社区税。
func EnsureOriginsDistributionGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var state distrtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[distrtypes.ModuleName], &state)
	state.Params.CommunityTax = sdkmath.LegacyZeroDec()
	genesis[distrtypes.ModuleName] = cdc.MustMarshalJSON(&state)
}

// EnsureOriginsMintGenesis 按 500ms 目标节奏校准每年区块数，并关闭固定供应链不需要的自动发行。
func EnsureOriginsMintGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var state minttypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[minttypes.ModuleName], &state)
	// Mint 每块计算发行量；0.5 秒链必须使用十倍 blocks_per_year，避免现实年度发行提高十倍。
	state.Params.BlocksPerYear = chainprofile.TargetBlocksPerYear
	zero := sdkmath.LegacyZeroDec()
	// 标准 x/mint 永久关闭，新增发行只允许由 x/ortokenomics 的平方根公式和年度上限执行；
	// Minter 当前值和 Params 调整边界必须同时归零，避免出现第二条发行通道。
	state.Minter.Inflation = zero
	state.Minter.AnnualProvisions = zero
	state.Params.InflationRateChange = zero
	state.Params.InflationMax = zero
	state.Params.InflationMin = zero
	genesis[minttypes.ModuleName] = cdc.MustMarshalJSON(&state)
}

// EnsureOriginsSlashingGenesis 写入协议规定的初始离线、Jail 和双签处罚参数。
func EnsureOriginsSlashingGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var state slashingtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[slashingtypes.ModuleName], &state)
	state.Params.SignedBlocksWindow = 20_000
	state.Params.MinSignedPerWindow = sdkmath.LegacyMustNewDecFromStr("0.95")
	state.Params.DowntimeJailDuration = 10 * time.Minute
	state.Params.SlashFractionDowntime = sdkmath.LegacyMustNewDecFromStr("0.0001")
	state.Params.SlashFractionDoubleSign = sdkmath.LegacyMustNewDecFromStr("0.05")
	genesis[slashingtypes.ModuleName] = cdc.MustMarshalJSON(&state)
}

// ApplyOriginsConsensusCadence 只校准顶层共识证据的块数有效期，并验证结果仍满足 CometBFT 约束。
func ApplyOriginsConsensusCadence(params *cmttypes.ConsensusParams) error {
	if params == nil {
		return fmt.Errorf("consensus params must not be nil")
	}
	// 证据时间、区块字节数和验证者公钥类型保持原值；区块 Gas 上限为 5000 万。
	params.Evidence.MaxAgeNumBlocks = chainprofile.TargetEvidenceMaxAgeNumBlocks
	params.Block.MaxGas = 50_000_000
	return params.ValidateBasic()
}

// EnsureOriginsICAGenesis 默认关闭 ICS-27 Host 与 Controller。
// IBC-Go v10 上游默认同时开启两端，且 Host allow_messages=["*"]；即使初始没有 channel，
// 09-localhost 连接或后续握手仍可激活直接 MessageRouter 路径。默认关闭并清空 allowlist，运行时 ICA Guard 继续作为治理误开时的兜底。
func EnsureOriginsICAGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var icaGenesis icagenesistypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[icatypes.ModuleName], &icaGenesis)
	icaGenesis.HostGenesisState.Params = icahosttypes.NewParams(false, []string{})
	icaGenesis.ControllerGenesisState.Params = icacontrollertypes.NewParams(false)
	genesis[icatypes.ModuleName] = cdc.MustMarshalJSON(&icaGenesis)
}

// EnsureOriginsFeeMarketGenesis 固定 Origins EVM 的 1 gwei 全局费用下限。
// London 激活后 Cosmos EVM 使用链上 min_gas_price 校验交易，不能只依赖节点本地 minimum-gas-prices。
func EnsureOriginsFeeMarketGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var feeGenesis feemarkettypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[feemarkettypes.ModuleName], &feeGenesis)
	feeGenesis.Params.NoBaseFee = false
	feeGenesis.Params.EnableHeight = 0
	feeGenesis.Params.BaseFee = DefaultEVMGasPrice
	feeGenesis.Params.MinGasPrice = DefaultEVMGasPrice
	// 500ms 下每秒区块数提高十倍，分母同步扩大十倍可保持基础费率的墙钟调节速度近似不变。
	feeGenesis.Params.BaseFeeChangeDenominator = chainprofile.TargetBaseFeeChangeDenominator
	genesis[feemarkettypes.ModuleName] = cdc.MustMarshalJSON(&feeGenesis)
}

// EnsureOriginsBankGenesis 确保 x/bank 默认 genesis 包含 uor 的 denom metadata。
func EnsureOriginsBankGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var bankGenesis banktypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[banktypes.ModuleName], &bankGenesis)
	bankGenesis.DenomMetadata = EnsureOriginsDenomMetadata(bankGenesis.DenomMetadata)
	genesis[banktypes.ModuleName] = cdc.MustMarshalJSON(&bankGenesis)
}

// EnsureOriginsDenomMetadata 在已有 Bank metadata 列表中新增或覆盖 Origins 主资产 metadata。
func EnsureOriginsDenomMetadata(existing []banktypes.Metadata) []banktypes.Metadata {
	updated := append([]banktypes.Metadata{}, existing...)
	for index, metadata := range updated {
		if metadata.Base == amount.BaseDenom {
			updated[index] = OriginsDenomMetadata()
			return updated
		}
	}
	return append(updated, OriginsDenomMetadata())
}

// OriginsDenomMetadata 返回 OR 主资产的 Bank metadata。
func OriginsDenomMetadata() banktypes.Metadata {
	// Cosmos EVM 在 InitGenesis 中会通过 Bank denom metadata 初始化 EVM coin info；
	// 因此默认 genesis 必须显式声明 uor -> orx 的 18 位精度关系。
	// Cosmos SDK 要求 denom 至少 3 个字符，链内 display denom 使用 orx，钱包展示符号仍使用 OR。
	return banktypes.Metadata{
		Description: "Origin Chain native staking and gas token",
		DenomUnits: []*banktypes.DenomUnit{
			{
				Denom:    amount.BaseDenom,
				Exponent: 0,
			},
			{
				Denom:    amount.DisplayDenom,
				Exponent: uint32(BaseDenomUnit),
				Aliases:  []string{"OR"},
			},
		},
		Base:    amount.BaseDenom,
		Display: amount.DisplayDenom,
		Name:    "Origin",
		Symbol:  "OR",
	}
}

// EnsureOriginsEVMGenesis 确保 x/evm 默认 genesis 显式激活 Origins 业务 precompile。
func EnsureOriginsEVMGenesis(cdc codec.JSONCodec, genesis GenesisState) {
	var evmGenesis evmtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[evmtypes.ModuleName], &evmGenesis)
	evmGenesis.Params.ActiveStaticPrecompiles = EnsureOriginsBusinessPrecompileAddresses(evmGenesis.Params.ActiveStaticPrecompiles)
	genesis[evmtypes.ModuleName] = cdc.MustMarshalJSON(&evmGenesis)
}

// EnsureOriginsBusinessPrecompileAddresses 将业务和管理 precompile 地址补入 active static precompile 集合。
// 这样本地链即使使用默认 genesis，也能直接从 EVM 调用 Origins 业务接口。
func EnsureOriginsBusinessPrecompileAddresses(active []string) []string {
	seenBusiness := make(map[common.Address]struct{}, len(originsprecompile.BusinessPrecompileAddresses))
	updated := make([]string, 0, len(active)+len(originsprecompile.BusinessPrecompileAddresses))
	for _, activeAddress := range active {
		if common.IsHexAddress(activeAddress) {
			address := common.HexToAddress(activeAddress)
			if slices.Contains(originsprecompile.BusinessPrecompileAddresses, address) {
				if _, seen := seenBusiness[address]; seen {
					// active_static_precompiles 可能来自手写 genesis；
					// 同一业务地址大小写不同也只应保留一份，避免激活列表出现重复项。
					continue
				}
				seenBusiness[address] = struct{}{}
				updated = append(updated, address.Hex())
				continue
			}
		}
		updated = append(updated, activeAddress)
	}
	for _, address := range originsprecompile.BusinessPrecompileAddresses {
		if _, seen := seenBusiness[address]; !seen {
			updated = append(updated, address.Hex())
		}
	}
	slices.Sort(updated)
	return updated
}
