package app

import (
	"slices"
	"testing"

	"github.com/cosmos/cosmos-sdk/x/genutil/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/stretchr/testify/require"
)

func TestGenesisInitializesEVMBeforeGenesisTransactions(t *testing.T) {
	// 创世注册交易经 EVM ante 校验；执行前必须已经初始化链的 EVM 币种。
	chain := newAppForORGenesisTest()
	modules := chain.ModuleManager.OrderInitGenesis
	evm := slices.Index(modules, evmtypes.ModuleName)
	genutil := slices.Index(modules, types.ModuleName)
	require.GreaterOrEqual(t, evm, 0)
	require.Greater(t, genutil, evm)
}
