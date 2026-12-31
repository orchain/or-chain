package origins

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"cosmossdk.io/collections"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdktestutil "github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/evm/x/vm/statedb"
	evmmocks "github.com/cosmos/evm/x/vm/types/mocks"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

// nilResponseRegistryMsgServer 模拟一个违反 gRPC MsgServer 契约、对所有业务写方法都返回 (nil, nil) 的中间件。
// precompile 位于共识执行路径，不能信任接口实现一定返回非 nil；这里集中覆盖 Registry 的四个入口。
type nilResponseRegistryMsgServer struct {
	registrytypes.UnimplementedMsgServer
}

func (*nilResponseRegistryMsgServer) RegisterAgent(context.Context, *registrytypes.MsgRegisterAgent) (*registrytypes.MsgRegisterAgentResponse, error) {
	return nil, nil
}

func (*nilResponseRegistryMsgServer) UpdateAgent(context.Context, *registrytypes.MsgUpdateAgent) (*registrytypes.MsgUpdateAgentResponse, error) {
	return nil, nil
}

func (*nilResponseRegistryMsgServer) RegisterWorkflow(context.Context, *registrytypes.MsgRegisterWorkflow) (*registrytypes.MsgRegisterWorkflowResponse, error) {
	return nil, nil
}

func (*nilResponseRegistryMsgServer) UpdateWorkflow(context.Context, *registrytypes.MsgUpdateWorkflow) (*registrytypes.MsgUpdateWorkflowResponse, error) {
	return nil, nil
}

// nilResponseRunMsgServer 对 Run 四个业务写方法返回 (nil, nil)，用于证明创建和更新路径采用相同的 fail-closed 语义。
type nilResponseRunMsgServer struct {
	runtypes.UnimplementedMsgServer
}

func (*nilResponseRunMsgServer) CreateAgentRun(context.Context, *runtypes.MsgCreateAgentRun) (*runtypes.MsgCreateAgentRunResponse, error) {
	return nil, nil
}

func (*nilResponseRunMsgServer) CreateWorkflowRun(context.Context, *runtypes.MsgCreateWorkflowRun) (*runtypes.MsgCreateWorkflowRunResponse, error) {
	return nil, nil
}

func (*nilResponseRunMsgServer) UpdateRunStatus(context.Context, *runtypes.MsgUpdateRunStatus) (*runtypes.MsgUpdateRunStatusResponse, error) {
	return nil, nil
}

func (*nilResponseRunMsgServer) CompleteRunResult(context.Context, *runtypes.MsgCompleteRunResult) (*runtypes.MsgCompleteRunResultResponse, error) {
	return nil, nil
}

// nilResponseResourceMsgServer 对 Resource 七个业务写方法返回 (nil, nil)，
// 覆盖挂牌、创建租约以及租约激活全额付款、取消和终止的全部 EVM 写入口。
type nilResponseResourceMsgServer struct {
	resourcetypes.UnimplementedMsgServer
}

func (*nilResponseResourceMsgServer) RegisterResource(context.Context, *resourcetypes.MsgRegisterResource) (*resourcetypes.MsgRegisterResourceResponse, error) {
	return nil, nil
}

func (*nilResponseResourceMsgServer) UpdateResource(context.Context, *resourcetypes.MsgUpdateResource) (*resourcetypes.MsgUpdateResourceResponse, error) {
	return nil, nil
}

func (*nilResponseResourceMsgServer) CreateLease(context.Context, *resourcetypes.MsgCreateLease) (*resourcetypes.MsgCreateLeaseResponse, error) {
	return nil, nil
}

func (*nilResponseResourceMsgServer) ActivateLease(context.Context, *resourcetypes.MsgActivateLease) (*resourcetypes.MsgActivateLeaseResponse, error) {
	return nil, nil
}

func (*nilResponseResourceMsgServer) CancelLease(context.Context, *resourcetypes.MsgCancelLease) (*resourcetypes.MsgCancelLeaseResponse, error) {
	return nil, nil
}

func (*nilResponseResourceMsgServer) TerminateLease(context.Context, *resourcetypes.MsgTerminateLease) (*resourcetypes.MsgTerminateLeaseResponse, error) {
	return nil, nil
}

type nilResponseRunKeeper struct{}

func (nilResponseRunKeeper) GetRun(context.Context, uint64) (runtypes.Run, error) {
	// 正确实现必须在 nil MsgServer 响应后立即返回，因此这个占位 Keeper 的结果不应影响断言。
	return runtypes.Run{}, nil
}

func (nilResponseRunKeeper) GetAuthorization(context.Context, uint64) (runtypes.RunSpendAuthorization, error) {
	return runtypes.RunSpendAuthorization{}, nil
}

func (nilResponseRunKeeper) GetRunUsageCharge(
	context.Context,
	collections.Pair[uint64, uint64],
) (runtypes.RunUsageCharge, error) {
	return runtypes.RunUsageCharge{}, nil
}

type nilResponseResourceKeeper struct{}

func (nilResponseResourceKeeper) GetResourceListing(context.Context, uint64) (resourcetypes.ResourceListing, error) {
	// updateResource 不得把 nil 原生响应当成功，更不得继续读取 Keeper 后生成成功日志。
	return resourcetypes.ResourceListing{Status: resourcetypes.ResourceStatusAvailable}, nil
}

func (nilResponseResourceKeeper) GetLeaseRecord(context.Context, uint64) (resourcetypes.LeaseRecord, error) {
	// createLease 必须先校验原生响应非 nil，不能继续读取这个占位租约并伪造成功事件。
	return resourcetypes.LeaseRecord{}, nil
}

func TestBusinessPrecompileWriteMethodsRejectNilNativeResponsesWithoutLogs(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	registryPrecompile := NewRegistryPrecompile(codec, &nilResponseRegistryMsgServer{})
	runPrecompile := NewRunPrecompile(codec, &nilResponseRunMsgServer{}, nilResponseRunKeeper{})
	resourcePrecompile := NewResourcePrecompile(codec, &nilResponseResourceMsgServer{}, nilResponseResourceKeeper{})
	caller := common.HexToAddress("0x1111111111111111111111111111111111111111")

	tests := []struct {
		name string
		call func(corevm.StateDB) ([]byte, error)
	}{
		{
			name: methodRegisterAgent,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := registryPrecompile.abi.Methods[methodRegisterAgent]
				return registryPrecompile.registerAgent(sdk.Context{}, stateDB, newRegistryTestContract(caller), &method, []interface{}{
					"Agent", "summary", "text", "ipfs://cover", big.NewInt(1), "ipfs://metadata", "fixed",
					big.NewInt(0), big.NewInt(0), big.NewInt(0), uint64(0),
				})
			},
		},
		{
			name: methodUpdateAgent,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := registryPrecompile.abi.Methods[methodUpdateAgent]
				return registryPrecompile.updateAgent(sdk.Context{}, stateDB, newRegistryTestContract(caller), &method, []interface{}{
					uint64(1), "Agent", "summary", "ipfs://cover", big.NewInt(1), registrytypes.RegistryStatusActive,
					"ipfs://metadata", "fixed", big.NewInt(0), big.NewInt(0), big.NewInt(0), uint64(0),
				})
			},
		},
		{
			name: methodRegisterWorkflow,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := registryPrecompile.abi.Methods[methodRegisterWorkflow]
				return registryPrecompile.registerWorkflow(sdk.Context{}, stateDB, newRegistryTestContract(caller), &method, []interface{}{
					"Workflow", "summary", big.NewInt(1), uint32(1), "ipfs://metadata",
				})
			},
		},
		{
			name: methodUpdateWorkflow,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := registryPrecompile.abi.Methods[methodUpdateWorkflow]
				return registryPrecompile.updateWorkflow(sdk.Context{}, stateDB, newRegistryTestContract(caller), &method, []interface{}{
					uint64(1), "Workflow", "summary", big.NewInt(1), uint32(1), registrytypes.RegistryStatusActive, "ipfs://metadata",
				})
			},
		},
		{
			name: methodCreateAgentRun,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := runPrecompile.abi.Methods[methodCreateAgentRun]
				contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
				return runPrecompile.createAgentRun(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(1), [32]byte{1}, "ipfs://input"})
			},
		},
		{
			name: methodCreateWorkflowRun,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := runPrecompile.abi.Methods[methodCreateWorkflowRun]
				contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
				return runPrecompile.createWorkflowRun(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(1), [32]byte{1}, "ipfs://input"})
			},
		},
		{
			name: methodUpdateRunStatus,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := runPrecompile.abi.Methods[methodUpdateRunStatus]
				contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
				return runPrecompile.updateRunStatus(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(1), runtypes.RunStatusRunning})
			},
		},
		{
			name: methodCompleteRunResult,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := runPrecompile.abi.Methods[methodCompleteRunResult]
				contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
				return runPrecompile.completeRunResult(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(1), "ipfs://result", [32]byte{2}, uint64(1), uint64(1), uint64(1),
				})
			},
		},
		{
			name: methodRegisterResource,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodRegisterResource]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.registerResource(sdk.Context{}, stateDB, contract, &method, []interface{}{
					"GPU", "us-east", "A100", caller, big.NewInt(1), big.NewInt(10), uint32(1),
				})
			},
		},
		{
			name: methodUpdateResource,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodUpdateResource]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.updateResource(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(1), "GPU", "us-east", "A100", caller, big.NewInt(1), big.NewInt(10),
					resourcetypes.ResourceStatusAvailable, uint32(1),
				})
			},
		},
		{
			name: methodCreateLease,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodCreateLease]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.createLease(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(1), caller, resourcetypes.BillingPeriodMonth, uint32(2),
				})
			},
		},
		{
			name: methodActivateLease,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodActivateLease]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.activateLease(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(1)})
			},
		},
		{
			name: methodCancelLease,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodCancelLease]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.cancelLease(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(1)})
			},
		},
		{
			name: methodTerminateLease,
			call: func(stateDB corevm.StateDB) ([]byte, error) {
				method := resourcePrecompile.abi.Methods[methodTerminateLease]
				contract := corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
				return resourcePrecompile.terminateLease(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(1), resourcetypes.TerminationReasonProviderFault,
				})
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stateDB := &capturingStateDB{}
			var output []byte
			var err error

			// 创建路径曾因直接解引用 nil 响应而 panic；更新路径曾误返回 true 并生成成功日志，两类回归必须同时阻断。
			require.NotPanics(t, func() {
				output, err = test.call(stateDB)
			})
			require.Nil(t, output)
			require.ErrorContains(t, err, "ORIGIN_INTERNAL_ERROR")
			require.Empty(t, stateDB.logs, "nil 原生响应不得生成可被索引器误认成成功的 EVM receipt log")
		})
	}
}

func TestBusinessPrecompileMalformedCalldataReturnsStableInvalidArgumentRevert(t *testing.T) {
	// Agent Run 的第三个参数是动态 URI；从完整规范调用构造截断与 offset 畸形样例。
	validDynamicCall, err := RunABI.Pack(methodCreateAgentRun, uint64(1), [32]byte{1}, "ipfs://input")
	require.NoError(t, err)
	malformedDynamicOffset := append([]byte(nil), validDynamicCall...)
	// 第三个参数是动态 string，其 head offset 位于 selector 后第 65~96 字节；
	// 把规范的 0x60 改成越过 calldata 末尾的 0xff，显式覆盖 ABI offset 畸形而不是业务字段错误。
	malformedDynamicOffset[4+95] = 0xff

	tests := []struct {
		name  string
		input []byte
	}{
		{name: "empty calldata", input: nil},
		{name: "short calldata", input: []byte{0x01, 0x02, 0x03}},
		{name: "unknown selector", input: []byte{0xde, 0xad, 0xbe, 0xef}},
		{name: "missing arguments", input: append([]byte(nil), RunABI.Methods[methodCreateAgentRun].ID...)},
		{name: "truncated dynamic argument", input: append([]byte(nil), validDynamicCall[:len(validDynamicCall)-1]...)},
		{name: "malformed dynamic offset", input: malformedDynamicOffset},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			precompile := NewRunPrecompile(addresscodec.NewBech32Codec("origins"), nil, nil)
			evm := newABIValidationEVM(t)
			caller := common.HexToAddress("0x3333333333333333333333333333333333333333")
			evm.SetTxContext(corevm.TxContext{Origin: caller, GasPrice: uint256.NewInt(1)})
			contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
			contract.Input = test.input

			output, runErr := precompile.Run(evm, contract, false)

			// calldata 边界错误必须是标准 EVM REVERT，并通过 Error(string) reason 暴露稳定业务错误码。
			require.ErrorIs(t, runErr, corevm.ErrExecutionReverted)
			reason, unpackErr := abi.UnpackRevert(output)
			require.NoError(t, unpackErr)
			require.Contains(t, reason, "ORIGIN_INVALID_ARGUMENT")
			require.Equal(t, output, evm.ReturnData())
		})
	}
}

func TestBusinessPrecompileReadonlyWriteKeepsEVMWriteProtectionReason(t *testing.T) {
	input, err := RunABI.Pack(methodUpdateRunStatus, uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	precompile := NewRunPrecompile(addresscodec.NewBech32Codec("origins"), nil, nil)
	evm := newABIValidationEVM(t)
	caller := common.HexToAddress("0x4444444444444444444444444444444444444444")
	evm.SetTxContext(corevm.TxContext{Origin: caller, GasPrice: uint256.NewInt(1)})
	contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	contract.Input = input

	output, runErr := precompile.Run(evm, contract, true)

	require.True(t, errors.Is(runErr, corevm.ErrExecutionReverted))
	reason, unpackErr := abi.UnpackRevert(output)
	require.NoError(t, unpackErr)
	// staticcall 写保护属于 EVM 执行语义，不是用户 calldata 格式错误；归类层不得把它改写为业务参数错误。
	require.Equal(t, corevm.ErrWriteProtection.Error(), reason)
	require.NotContains(t, reason, "ORIGIN_INVALID_ARGUMENT")
}

func newABIValidationEVM(t *testing.T) *corevm.EVM {
	t.Helper()
	storeKey := storetypes.NewKVStoreKey("origins_precompile_calldata_test")
	transientKey := storetypes.NewTransientStoreKey("origins_precompile_calldata_test_transient")
	ctx := sdktestutil.DefaultContext(storeKey, transientKey)
	stateDB := statedb.New(ctx, evmmocks.NewEVMKeeper(), statedb.NewEmptyTxConfig())
	// 使用真实 Cosmos EVM StateDB 触发 RunNativeAction 与 ReturnRevertError，避免只测试辅助函数而漏掉 REVERT 编码层。
	return corevm.NewEVM(corevm.BlockContext{}, stateDB, params.TestChainConfig, corevm.Config{})
}
