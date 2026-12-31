package types_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

func TestBusinessAmountContractsUseNativeUORCoins(t *testing.T) {
	// 1 OR 固定等于 10^18 uor；这里直接使用 sdk.Coin 构造跨模块金额，
	// 用编译期字段检查保证 Registry、Run、Resource 不会退回 uint64 或字符串金额模型。
	oneOR := sdk.NewInt64Coin("uor", 1_000_000_000_000_000_000)
	zeroOR := sdk.NewInt64Coin("uor", 0)

	agent := registrytypes.Agent{
		PriceUor:           oneOR,
		BaseUor:            oneOR,
		InputTokenRateUor:  oneOR,
		OutputTokenRateUor: oneOR,
	}
	workflow := registrytypes.Workflow{PriceUor: oneOR}
	run := runtypes.Run{
		Payee:      "origins1payee",
		PriceUor:   oneOR,
		ChargedUor: zeroOR,
	}
	// Resource v4 同时保存包月与包年权威价格，不再存在“任意租期共用一个固定价”的字段。
	resource := resourcetypes.ResourceListing{MonthlyPriceUor: oneOR, YearlyPriceUor: oneOR}

	require.True(t, agent.PriceUor.Equal(oneOR))
	require.True(t, workflow.PriceUor.Equal(oneOR))
	require.True(t, run.PriceUor.Equal(oneOR))
	require.True(t, run.ChargedUor.Equal(zeroOR))
	require.True(t, resource.MonthlyPriceUor.Equal(oneOR))
	require.True(t, resource.YearlyPriceUor.Equal(oneOR))
}
