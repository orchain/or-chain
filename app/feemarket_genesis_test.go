package app

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/stretchr/testify/require"
)

func TestEnsureOriginsFeeMarketGenesisUsesOneGweiFloor(t *testing.T) {
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	original := feemarkettypes.DefaultGenesisState()
	genesis := GenesisState{
		feemarkettypes.ModuleName: cdc.MustMarshalJSON(original),
	}

	// Cosmos EVM 在 London 激活后读取链上 FeeMarket 参数校验交易费用；
	// 该测试锁定新链创世时必须同时启用 Base Fee 并设置 1 gwei 全局下限。
	EnsureOriginsFeeMarketGenesis(cdc, genesis)

	var updated feemarkettypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[feemarkettypes.ModuleName], &updated)
	oneGwei := sdkmath.LegacyNewDec(1_000_000_000)
	require.False(t, updated.Params.NoBaseFee)
	require.Equal(t, int64(0), updated.Params.EnableHeight)
	require.True(t, updated.Params.BaseFee.Equal(oneGwei))
	require.True(t, updated.Params.MinGasPrice.Equal(oneGwei))
	// 出块提速十倍时把分母扩大十倍，使基础费率在相同墙钟时间内的最大变化速度近似保持不变。
	require.Equal(t, uint32(80), updated.Params.BaseFeeChangeDenominator)
	require.NoError(t, updated.Params.Validate())
}
