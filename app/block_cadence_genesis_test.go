package app

import (
	"testing"
	"time"

	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/stretchr/testify/require"
)

func TestEnsureOriginsBlockCadenceGenesisUses500msEquivalentParams(t *testing.T) {
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	genesis := GenesisState{
		minttypes.ModuleName:      cdc.MustMarshalJSON(minttypes.DefaultGenesisState()),
		distrtypes.ModuleName:     cdc.MustMarshalJSON(distrtypes.DefaultGenesisState()),
		stakingtypes.ModuleName:   cdc.MustMarshalJSON(stakingtypes.DefaultGenesisState()),
		slashingtypes.ModuleName:  cdc.MustMarshalJSON(slashingtypes.DefaultGenesisState()),
		feemarkettypes.ModuleName: cdc.MustMarshalJSON(feemarkettypes.DefaultGenesisState()),
	}

	// 三个按块执行的经济/安全模块必须作为一组校准；只改其中任意一个都会改变单位墙钟时间语义。
	EnsureOriginsMintGenesis(cdc, genesis)
	EnsureOriginsStakingGenesis(cdc, genesis)
	EnsureOriginsDistributionGenesis(cdc, genesis)
	EnsureOriginsSlashingGenesis(cdc, genesis)
	EnsureOriginsFeeMarketGenesis(cdc, genesis)

	var mintGenesis minttypes.GenesisState
	var slashingGenesis slashingtypes.GenesisState
	var stakingGenesis stakingtypes.GenesisState
	var distributionGenesis distrtypes.GenesisState
	var feeGenesis feemarkettypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[minttypes.ModuleName], &mintGenesis)
	cdc.MustUnmarshalJSON(genesis[slashingtypes.ModuleName], &slashingGenesis)
	cdc.MustUnmarshalJSON(genesis[stakingtypes.ModuleName], &stakingGenesis)
	cdc.MustUnmarshalJSON(genesis[distrtypes.ModuleName], &distributionGenesis)
	cdc.MustUnmarshalJSON(genesis[feemarkettypes.ModuleName], &feeGenesis)
	require.Equal(t, uint64(63_115_200), mintGenesis.Params.BlocksPerYear)
	// 标准 x/mint 必须关闭，OR 新增发行只能走 x/ortokenomics；
	// 只把当前 inflation 设零而保留 min/max 会让 BeginBlock 再次把它推高，因此五个字段必须一起锁零。
	require.True(t, mintGenesis.Minter.Inflation.IsZero())
	require.True(t, mintGenesis.Minter.AnnualProvisions.IsZero())
	require.True(t, mintGenesis.Params.InflationRateChange.IsZero())
	require.True(t, mintGenesis.Params.InflationMax.IsZero())
	require.True(t, mintGenesis.Params.InflationMin.IsZero())
	require.Equal(t, int64(20_000), slashingGenesis.Params.SignedBlocksWindow)
	require.Equal(t, "0.950000000000000000", slashingGenesis.Params.MinSignedPerWindow.String())
	require.Equal(t, 10*time.Minute, slashingGenesis.Params.DowntimeJailDuration)
	require.Equal(t, "0.000100000000000000", slashingGenesis.Params.SlashFractionDowntime.String())
	require.Equal(t, "0.050000000000000000", slashingGenesis.Params.SlashFractionDoubleSign.String())
	require.Equal(t, uint32(1_000), stakingGenesis.Params.MaxValidators)
	// 解押按共识时间等待 24 小时，与 500ms 出块节奏无关。
	require.Equal(t, 24*time.Hour, stakingGenesis.Params.UnbondingTime)
	require.Equal(t, "0.100000000000000000", stakingGenesis.Params.MinCommissionRate.String())
	require.True(t, distributionGenesis.Params.CommunityTax.IsZero())
	require.Equal(t, uint32(80), feeGenesis.Params.BaseFeeChangeDenominator)
	require.NoError(t, mintGenesis.Params.Validate())
	require.NoError(t, slashingGenesis.Params.Validate())
	require.NoError(t, feeGenesis.Params.Validate())
}

func TestApplyOriginsConsensusCadencePreservesUnrelatedFields(t *testing.T) {
	params := cmttypes.DefaultConsensusParams()
	params.Block.MaxBytes = 12_345_678
	params.Validator.PubKeyTypes = []string{cmttypes.ABCIPubKeyTypeEd25519}
	originalDuration := params.Evidence.MaxAgeDuration

	// 500ms 迁移只把证据的“块数上限”扩大十倍；时间上限、块容量和签名算法不得被辅助函数重置。
	require.NoError(t, ApplyOriginsConsensusCadence(params))
	require.Equal(t, int64(1_000_000), params.Evidence.MaxAgeNumBlocks)
	require.Equal(t, int64(12_345_678), params.Block.MaxBytes)
	require.Equal(t, int64(50_000_000), params.Block.MaxGas)
	require.Equal(t, originalDuration, params.Evidence.MaxAgeDuration)
	require.Equal(t, []string{cmttypes.ABCIPubKeyTypeEd25519}, params.Validator.PubKeyTypes)
}

func TestApplyOriginsConsensusCadenceRejectsNil(t *testing.T) {
	// 缺失顶层 consensus.params 的 Genesis 不能静默补猜默认值，否则可能覆盖用户选择的验证者密钥类型。
	require.ErrorContains(t, ApplyOriginsConsensusCadence(nil), "must not be nil")
}
