package app

import (
	"testing"

	icagenesistypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/genesis/types"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"
	"github.com/stretchr/testify/require"
)

func TestEnsureOriginsICAGenesisDisablesUnusedHostAndController(t *testing.T) {
	cdc := appAnteTestCodec()
	upstreamDefault := icagenesistypes.DefaultGenesis()
	// IBC-Go v10 默认开启 Host/Controller 且 Host allow_messages=["*"]；
	// 测试必须先证明输入确实是危险上游默认值，避免未来依赖升级后断言变成不覆盖任何差异的空测试。
	require.True(t, upstreamDefault.HostGenesisState.Params.HostEnabled)
	require.Equal(t, []string{"*"}, upstreamDefault.HostGenesisState.Params.AllowMessages)
	require.True(t, upstreamDefault.ControllerGenesisState.Params.ControllerEnabled)

	genesis := GenesisState{
		icatypes.ModuleName: cdc.MustMarshalJSON(upstreamDefault),
	}
	EnsureOriginsICAGenesis(cdc, genesis)

	var actual icagenesistypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[icatypes.ModuleName], &actual)
	// 本期需求没有 ICA 跨链执行能力；默认 Genesis 必须关闭两端并清空 allowlist，
	// 运行时 Router Guard 只作为旧状态或治理误开启时的第二道防线。
	require.False(t, actual.HostGenesisState.Params.HostEnabled)
	require.Empty(t, actual.HostGenesisState.Params.AllowMessages)
	require.False(t, actual.ControllerGenesisState.Params.ControllerEnabled)
	require.NoError(t, actual.Validate())
}
