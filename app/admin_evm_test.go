package app

import (
	"slices"
	"testing"

	coreheader "cosmossdk.io/core/header"
	abci "github.com/cometbft/cometbft/abci/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	pc "orchain/precompiles/origins"
)

// 用真实应用和 EVM 缓存验证钱包身份、全量参数写入、过期快照、交接及旧管理员失权。
func TestAdminEVMRoundTrip(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	for _, module := range []string{"registry", "run", "resource"} {
		businessParamsUpdateForTest(t, chain, ctx, module)
	}
	admin, next := common.HexToAddress("0x1111"), common.HexToAddress("0x2222")
	codec := chain.AuthKeeper.AddressCodec()
	addr, err := codec.BytesToString(admin.Bytes())
	require.NoError(t, err)
	require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, addr))
	require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, ""))
	config := evmtypes.DefaultParams()
	contract, ok, err := chain.EVMKeeper.GetStaticPrecompileInstance(&config, pc.AdminAddress)
	require.NoError(t, err)
	require.True(t, ok)
	// 每笔交易重建状态缓存；失败时不提交，成功写入必须产生管理日志。
	call := func(who common.Address, name string, success bool, args ...any) []byte {
		t.Helper()
		state := statedb.New(ctx, chain.EVMKeeper, statedb.NewEmptyTxConfig())
		machine := vm.NewEVM(vm.BlockContext{}, state, params.TestChainConfig, vm.Config{})
		machine.TxContext.Origin = who
		input, e := pc.AdminABI.Pack(name, args...)
		require.NoError(t, e)
		view := pc.AdminABI.Methods[name].IsConstant()
		// 通过实际 EVM 调度分配 gas 并构造预编译调用上下文，避免手工设置被调用地址。
		out, _, e := machine.RunPrecompiledContract(contract, who, input, 10000000, uint256.NewInt(0), view, nil)
		if !success {
			require.Error(t, e)
			return nil
		}
		require.NoError(t, e, "%s %s", name, out)
		if !view {
			require.Len(t, state.Logs(), 1)
			// 浏览器按发出事件的地址、签名人和操作名确认交易，逐项核对真实日志。
			event := pc.AdminABI.Events["AdminAction"]
			entry := state.Logs()[0]
			require.Equal(t, pc.AdminAddress, entry.Address)
			require.Equal(t, []common.Hash{event.ID, common.BytesToHash(who.Bytes())}, entry.Topics)
			fields, err := event.Inputs.NonIndexed().Unpack(entry.Data)
			require.NoError(t, err)
			require.Equal(t, []any{name}, fields)
			require.NoError(t, state.Commit())
		}
		return out
	}
	for _, group := range []string{"Run", "Registry", "Resource", "Tokenomics"} {
		getter := "get" + group + "Params"
		raw := call(admin, getter, true)
		values, e := pc.AdminABI.Unpack(getter, raw)
		require.NoError(t, e)
		// 经济参数开头的币种及末尾的暂停状态和版本只读，暂停通过专用方法修改。
		if group == "Tokenomics" {
			values = values[1 : len(values)-2]
		}
		values[0] = values[0].(uint64) + 1
		args := append([]any{[32]byte(crypto.Keccak256Hash(raw))}, values...)
		setter := "update" + group + "Params"
		call(next, setter, false, args...)
		call(admin, setter, true, args...)
		call(admin, setter, false, args...)
		require.NotEqual(t, raw, call(admin, getter, true))
	}
	snapshot := func(name string) [32]byte { return crypto.Keccak256Hash(call(admin, name, true)) }
	// 对同一份有效数据分别模拟代理代调、携款、只读写入及委托调用。
	// 失败时既不能留下成功事件，也不能污染下一笔直接调用所使用的状态。
	original := snapshot("getTokenomicsParams")
	input, err := pc.AdminABI.Pack("setRewardPaused", original, true)
	require.NoError(t, err)
	for _, tc := range []struct {
		caller   common.Address
		origin   common.Address
		value    *uint256.Int
		readonly bool
	}{
		{admin, next, uint256.NewInt(0), false},
		{admin, admin, uint256.NewInt(1), false},
		{admin, admin, uint256.NewInt(0), true},
		{admin, admin, nil, true},
	} {
		db := statedb.New(ctx, chain.EVMKeeper, statedb.NewEmptyTxConfig())
		machine := vm.NewEVM(vm.BlockContext{}, db, params.TestChainConfig, vm.Config{})
		machine.TxContext.Origin = tc.origin
		_, _, err := machine.RunPrecompiledContract(contract, tc.caller, input, 10000000, tc.value, tc.readonly, nil)
		require.Error(t, err)
		require.Empty(t, db.Logs())
	}
	call(admin, "setRewardPaused", true, original, true)
	call(admin, "proposeAdmin", true, snapshot("getAdmin"), next)
	call(admin, "acceptAdmin", false, snapshot("getAdmin"))
	call(next, "acceptAdmin", true, snapshot("getAdmin"))
	call(admin, "setRewardPaused", false, snapshot("getTokenomicsParams"), false)
	call(next, "setRewardPaused", true, snapshot("getTokenomicsParams"), false)
}

// 验证旧网络的标准升级入口只激活新地址，保留其余模块版本、EVM 配置及管理员。
func TestAdminEVMUpgrade(t *testing.T) {
	for _, id := range []string{"origins-dev-2", "origins-1"} {
		t.Run(id, func(t *testing.T) {
			chain, ctx := gasFeeTestContext(t)
			ctx = ctx.WithChainID(id).WithHeaderInfo(coreheader.Info{Height: ctx.BlockHeight(), ChainID: id})
			versions := chain.ModuleManager.GetVersionMap()
			require.NoError(t, chain.UpgradeKeeper.SetModuleVersionMap(ctx, versions))
			p := evmtypes.DefaultParams()
			p.ActiveStaticPrecompiles = slices.DeleteFunc(slices.Clone(p.ActiveStaticPrecompiles), func(v string) bool { return v == pc.AdminAddress.Hex() })
			require.NoError(t, chain.EVMKeeper.SetParams(ctx, p))
			require.NoError(t, chain.UpgradeKeeper.ScheduleUpgrade(ctx, upgradetypes.Plan{Name: AdminEVMUpgradeName, Height: ctx.BlockHeight()}))
			_, e := chain.BaseApp.PreBlocker()(ctx, &abci.RequestFinalizeBlock{Height: ctx.BlockHeight()})
			require.NoError(t, e)
			updated := chain.EVMKeeper.GetParams(ctx)
			require.Contains(t, updated.ActiveStaticPrecompiles, pc.AdminAddress.Hex())
			updated.ActiveStaticPrecompiles = slices.DeleteFunc(updated.ActiveStaticPrecompiles, func(v string) bool { return v == pc.AdminAddress.Hex() })
			require.Equal(t, p, updated)
			after, e := chain.UpgradeKeeper.GetModuleVersionMap(ctx)
			require.NoError(t, e)
			require.Equal(t, versions, after)
		})
	}
}

// 执行器与管理员重合时只允许普通的管理交易，候选人只有接受权限。
func TestAdminEVMDualRole(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	admin := appAnteTestRunOperator(t)
	pending := appAnteTestResourceOperator(t)
	require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, admin))
	require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, pending))
	data, err := pc.AdminABI.Pack("setRewardPaused", [32]byte{}, true)
	require.NoError(t, err)
	// 使用隔离测试密钥签出真实的 EVM 交易，确认恢复的发送人就是兼任执行器的管理员。
	approve := appAnteTestSignedExecutorEthereumMsg(t, pc.AdminAddress, data, admin)
	// 即使新二进制已包含管理代码，链上未激活前也不能让执行器发送这类交易。
	params := evmtypes.DefaultParams()
	params.ActiveStaticPrecompiles = slices.DeleteFunc(slices.Clone(params.ActiveStaticPrecompiles), func(v string) bool { return v == pc.AdminAddress.Hex() })
	require.NoError(t, chain.EVMKeeper.SetParams(ctx, params))
	require.False(t, chain.isDirectAdminMessage(ctx, approve, admin))
	require.NoError(t, chain.EVMKeeper.EnableStaticPrecompiles(ctx, pc.AdminAddress))
	require.True(t, chain.isDirectAdminMessage(ctx, approve, admin))
	require.False(t, chain.isDirectAdminMessage(ctx, approve, pending))
	require.False(t, chain.isDirectAdminMessage(ctx, appAnteTestSetCodeEthereumMsg(t, pc.AdminAddress, data), admin))
	require.False(t, chain.isDirectAdminMessage(ctx, appAnteTestEthereumMsg(pc.RunAddress, data), admin))
	accept, err := pc.AdminABI.Pack("acceptAdmin", [32]byte{})
	require.NoError(t, err)
	require.True(t, chain.isDirectAdminMessage(ctx, appAnteTestEthereumMsg(pc.AdminAddress, accept), pending))
}
