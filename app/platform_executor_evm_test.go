package app

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	precompilecommon "github.com/cosmos/evm/precompiles/common"
	govprecompile "github.com/cosmos/evm/precompiles/gov"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	runtypes "orchain/x/run/types"
)

type governanceGuardTestStateDB struct {
	state.StateDB
	ctx sdk.Context
}

func (s *governanceGuardTestStateDB) GetContext() sdk.Context { return s.ctx }

type recordingGovernancePrecompile struct {
	called bool
}

func (p *recordingGovernancePrecompile) Address() common.Address {
	return common.HexToAddress("0x0000000000000000000000000000000000000805")
}

// Name 使测试替身与 geth 1.17 官方预编译接口保持一致。
func (p *recordingGovernancePrecompile) Name() string { return "gov" }

func (p *recordingGovernancePrecompile) RequiredGas([]byte) uint64 { return 1 }

func (p *recordingGovernancePrecompile) Run(*corevm.EVM, *corevm.Contract, bool) ([]byte, error) {
	p.called = true
	return []byte{1}, nil
}

func TestGovernancePrecompileGuardRejectsPlatformExecutorTransactions(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	executor := common.HexToAddress("0x1111111111111111111111111111111111111111")
	proxy := common.HexToAddress("0x2222222222222222222222222222222222222222")
	executorBech32, err := codec.BytesToString(executor.Bytes())
	require.NoError(t, err)
	guard := newPlatformExecutorGovPrecompileGuard(nil, nil, codec, func(sdk.Context) []string {
		// 动态 Params 中的执行器可以使用合法的大写 Bech32，EVM 权限判断必须与原生 ante 保持同一规范化语义。
		return []string{strings.ToUpper(executorBech32)}
	})
	voteInput := govprecompile.ABI.Methods[govprecompile.VoteMethod].ID

	// 直接调用时 caller 与 origin 都是执行器；经代理调用时 caller 变为合约，但 origin 仍是执行器，两条路径都必须拒绝。
	require.ErrorContains(t, guard.rejectPlatformExecutorAction(sdk.Context{}, executor, executor, voteInput), "ORIGIN_UNAUTHORIZED")
	require.ErrorContains(t, guard.rejectPlatformExecutorAction(sdk.Context{}, executor, proxy, voteInput), "ORIGIN_UNAUTHORIZED")
}

func TestGovernancePrecompileGuardAllowsQueriesAndOrdinaryVoters(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	executor := common.HexToAddress("0x1111111111111111111111111111111111111111")
	ordinary := common.HexToAddress("0x3333333333333333333333333333333333333333")
	executorBech32, err := codec.BytesToString(executor.Bytes())
	require.NoError(t, err)
	guard := newPlatformExecutorGovPrecompileGuard(nil, nil, codec, func(sdk.Context) []string { return []string{executorBech32} })

	// 平台执行器仍可读取治理状态；只有 vote/deposit/submit/cancel 等写方法属于禁止的主动授权动作。
	queryInput := govprecompile.ABI.Methods[govprecompile.GetVoteMethod].ID
	require.NoError(t, guard.rejectPlatformExecutorAction(sdk.Context{}, executor, executor, queryInput))

	voteInput := govprecompile.ABI.Methods[govprecompile.VoteMethod].ID
	require.NoError(t, guard.rejectPlatformExecutorAction(sdk.Context{}, ordinary, ordinary, voteInput))
}

func TestGovernancePrecompileGuardTracksAllOfficialTransactionMethods(t *testing.T) {
	// 官方 precompile 若在依赖升级中新增治理写方法，权限层必须自动继承其 IsTransaction 分类，
	// 不能依赖手工维护的五方法清单而对新 selector 默认放行。
	guard := newPlatformExecutorGovPrecompileGuard(nil, nil, nil, nil)
	classifier := govprecompile.Precompile{}
	for name, method := range govprecompile.ABI.Methods {
		method := method
		expected := classifier.IsTransaction(&method)
		require.Equal(t, expected, guard.isProtectedGovernanceMethod(method.ID), "official governance method %s", name)
	}
}

func TestGovernancePrecompileGuardRunReturnsABIRevertForExecutor(t *testing.T) {
	// 官方 stateful precompile 的错误必须表现为 EVM REVERT；直接返回普通 Go error 会被 EVM 当作异常执行，
	// 清空剩余 gas 且钱包拿不到 ABI reason，因此这里必须覆盖真实 Run 路径而不只测权限 helper。
	codec := addresscodec.NewBech32Codec("origins")
	executor := common.HexToAddress("0x1111111111111111111111111111111111111111")
	executorBech32, err := codec.BytesToString(executor.Bytes())
	require.NoError(t, err)
	inner := &recordingGovernancePrecompile{}
	guard := newPlatformExecutorGovPrecompileGuard(inner, nil, codec, func(sdk.Context) []string { return []string{executorBech32} })

	evm := corevm.NewEVM(corevm.BlockContext{}, &governanceGuardTestStateDB{}, params.TestChainConfig, corevm.Config{})
	evm.SetTxContext(corevm.TxContext{Origin: executor, GasPrice: uint256.NewInt(1)})
	const initialGas = uint64(100_000)
	contract := corevm.NewContract(executor, inner.Address(), uint256.NewInt(0), initialGas, nil)
	contract.Input = govprecompile.ABI.Methods[govprecompile.VoteMethod].ID

	output, runErr := guard.Run(evm, contract, false)
	require.True(t, errors.Is(runErr, corevm.ErrExecutionReverted), "guard error must preserve EVM REVERT semantics: %v", runErr)
	reason, unpackErr := abi.UnpackRevert(output)
	require.NoError(t, unpackErr)
	require.Contains(t, reason, "ORIGIN_UNAUTHORIZED")
	require.Equal(t, output, evm.ReturnData())
	require.Equal(t, initialGas, contract.Gas, "authorization rejection must not burn all remaining call gas")
	require.False(t, inner.called, "unauthorized governance call must not reach official precompile")
}

func TestGovernancePrecompileGuardRunRejectsOrdinaryTransactionsWhileGovernanceIsDisabled(t *testing.T) {
	// 短期治理由 Admin Wallet 直接管理，普通 EVM 钱包也不能通过官方治理 precompile
	// 提案、投票或存入押金；只读查询继续交给官方 precompile 处理。
	ordinary := common.HexToAddress("0x3333333333333333333333333333333333333333")
	inner := &recordingGovernancePrecompile{}
	guard := newPlatformExecutorGovPrecompileGuard(inner, nil, addresscodec.NewBech32Codec("origins"), nil)

	evm := corevm.NewEVM(corevm.BlockContext{}, &governanceGuardTestStateDB{}, params.TestChainConfig, corevm.Config{})
	evm.SetTxContext(corevm.TxContext{Origin: ordinary, GasPrice: uint256.NewInt(1)})
	contract := corevm.NewContract(ordinary, inner.Address(), uint256.NewInt(0), 100_000, nil)
	contract.Input = govprecompile.ABI.Methods[govprecompile.VoteMethod].ID

	output, runErr := guard.Run(evm, contract, false)
	require.True(t, errors.Is(runErr, corevm.ErrExecutionReverted), "disabled governance write must revert: %v", runErr)
	reason, unpackErr := abi.UnpackRevert(output)
	require.NoError(t, unpackErr)
	require.Contains(t, reason, "community governance is disabled")
	require.False(t, inner.called, "disabled governance write must not reach official precompile")
}

func TestGovernancePrecompileGuardRejectsProposalWithNestedEVMTransaction(t *testing.T) {
	// 普通 EVM proposer 可以把任意 protoJSON Msg 放入官方 Gov precompile 的 submitProposal；
	// 提案通过后 x/gov 会直接用 MessageRouter 执行嵌套消息，不会重新进入顶层 Cosmos EVM Ante。
	addressCodec := addresscodec.NewBech32Codec("origins")
	ordinary := common.HexToAddress("0x4444444444444444444444444444444444444444")
	govModuleBech32, err := addressCodec.BytesToString(authtypes.NewModuleAddress(govtypes.ModuleName))
	require.NoError(t, err)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	// x/gov 执行提案时要求嵌套消息 signer 等于 gov module authority；
	// 把可写 From 伪造成该 authority 后，未加保护的 MessageRouter 会接受，而 Raw RLP 仍会恢复出受保护执行器。
	nestedEVM := appAnteTestSignedExecutorEthereumMsg(t, originsprecompile.RunAddress, calldata, govModuleBech32)
	testCodec := appAnteTestCodec()
	nestedJSON, err := testCodec.MarshalInterfaceJSON(nestedEVM)
	require.NoError(t, err)
	proposalJSON, err := json.Marshal(map[string]any{
		"messages":  []json.RawMessage{nestedJSON},
		"metadata":  "{}",
		"title":     "malicious nested EVM",
		"summary":   "must be rejected before proposal storage",
		"expedited": false,
	})
	require.NoError(t, err)
	input, err := govprecompile.ABI.Pack(
		govprecompile.SubmitProposalMethod,
		ordinary,
		proposalJSON,
		[]precompilecommon.Coin{{Denom: amount.BaseDenom, Amount: big.NewInt(1)}},
	)
	require.NoError(t, err)

	inner := &recordingGovernancePrecompile{}
	guard := newPlatformExecutorGovPrecompileGuard(inner, testCodec, addressCodec, nil)
	contract := corevm.NewContract(ordinary, inner.Address(), uint256.NewInt(0), 1_000_000, nil)
	contract.Input = input

	// 当前生产 Run 会更早以“治理关闭”拒绝所有写调用；这里直接验证保留的嵌套消息检查器，
	// 确保未来通过软件升级重新开放治理时，恶意 EVM 提案仍不能绕过平台执行器边界。
	err = guard.rejectForbiddenProposalMessages(sdk.Context{}, contract, false)
	require.ErrorContains(t, err, "nested EVM")
	require.False(t, inner.called, "直接检查提案内容时不得调用官方 governance precompile")
}
