package origins

import (
	"context"
	"math/big"
	"strings"
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

func TestNormalizeErrorMapsResourceInsufficientBalance(t *testing.T) {
	err := normalizeError(resourcetypes.ErrInsufficientBalance.Wrap("lease payment"))

	require.Error(t, err)
	// 资源租赁支付失败要暴露为资金不足，EVM 前端才能提示用户充值而不是检查参数格式。
	require.Contains(t, err.Error(), "ORIGIN_INSUFFICIENT_FUNDS")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_ARGUMENT")
}

func TestRunPrecompileFailedStatusDoesNotRequireKeeperOrEmitRefund(t *testing.T) {
	runServer := &recordingRunMsgServer{}
	precompile := NewRunPrecompile(addresscodec.NewBech32Codec("origins"), runServer, nil)
	method := precompile.abi.Methods[methodUpdateRunStatus]
	contract := corevm.NewContract(
		common.HexToAddress("0x1111111111111111111111111111111111111111"),
		RunAddress,
		uint256.NewInt(0),
		1_000_000,
		nil,
	)

	stateDB := &capturingStateDB{}
	_, err := precompile.updateRunStatus(
		emptySDKContextForPrecompileTest(),
		stateDB,
		contract,
		&method,
		[]interface{}{uint64(1), runtypes.RunStatusFailed},
	)

	require.NoError(t, err)
	// Run 不再冻结预算，failed 只有状态事实，不需要读取 Run 生成退款事件。
	require.Equal(t, 1, runServer.updateRunStatusCalls)
	require.Len(t, stateDB.logs, 1)
	require.Equal(t, RunABI.Events[eventRunStatusUpdated].ID, stateDB.logs[0].Topics[0])
}

func TestRunPrecompileCreateRequiresRunKeeperForPayeeAndCostEvent(t *testing.T) {
	runServer := &recordingRunMsgServer{}
	precompile := NewRunPrecompile(addresscodec.NewBech32Codec("origins"), runServer, nil)
	method := precompile.abi.Methods[methodCreateAgentRun]
	contract := corevm.NewContract(
		common.HexToAddress("0x3333333333333333333333333333333333333333"),
		RunAddress,
		uint256.NewInt(0),
		1_000_000,
		nil,
	)

	_, err := precompile.createAgentRun(
		emptySDKContextForPrecompileTest(), nil, contract, &method,
		[]interface{}{uint64(1), [32]byte{1}, "ipfs://input"},
	)

	require.ErrorContains(t, err, "run keeper")
	// RunCreated 需要 payee、authorization_id 与计费快照，因此 Keeper 缺失必须在创建原生 Run 前失败。
	require.Zero(t, runServer.createAgentRunCalls)
}

func TestResourcePrecompileUpdateRequiresResourceKeeperBeforeMsgServer(t *testing.T) {
	resourceServer := &recordingResourceMsgServer{}
	precompile := NewResourcePrecompile(addresscodec.NewBech32Codec("origins"), resourceServer, nil)
	method := precompile.abi.Methods[methodUpdateResource]
	contract := corevm.NewContract(
		common.HexToAddress("0x2222222222222222222222222222222222222222"),
		ResourceAddress,
		uint256.NewInt(0),
		1_000_000,
		nil,
	)

	_, err := precompile.updateResource(
		emptySDKContextForPrecompileTest(),
		nil,
		contract,
		&method,
		[]interface{}{
			uint64(1),
			"A100 Node",
			"us-east",
			"A100 80G x 1",
			common.HexToAddress("0x4444444444444444444444444444444444444444"),
			big.NewInt(1_000_000_000_000_000_000),
			// 测试只需提供合法的包年价；9 OR 可由 int64 构造且不超过 1 OR 月价的十二倍上限。
			big.NewInt(9_000_000_000_000_000_000),
			resourcetypes.ResourceStatusAvailable,
			uint32(1),
		},
	)

	require.ErrorContains(t, err, "resource keeper")
	// updateResource 成功后要读取最终派生状态写入 EVM log；
	// ResourceKeeper 缺失属于配置错误，必须在调用 MsgServer 写状态前暴露。
	require.Zero(t, resourceServer.updateResourceCalls)
}

type recordingRunMsgServer struct {
	runtypes.UnimplementedMsgServer
	updateRunStatusCalls int
	createAgentRunCalls  int
}

func (s *recordingRunMsgServer) CreateAgentRun(context.Context, *runtypes.MsgCreateAgentRun) (*runtypes.MsgCreateAgentRunResponse, error) {
	s.createAgentRunCalls++
	return &runtypes.MsgCreateAgentRunResponse{RunId: 1}, nil
}

func (s *recordingRunMsgServer) UpdateRunStatus(context.Context, *runtypes.MsgUpdateRunStatus) (*runtypes.MsgUpdateRunStatusResponse, error) {
	s.updateRunStatusCalls++
	return &runtypes.MsgUpdateRunStatusResponse{}, nil
}

type recordingResourceMsgServer struct {
	resourcetypes.UnimplementedMsgServer
	updateResourceCalls int
}

func (s *recordingResourceMsgServer) UpdateResource(context.Context, *resourcetypes.MsgUpdateResource) (*resourcetypes.MsgUpdateResourceResponse, error) {
	s.updateResourceCalls++
	return &resourcetypes.MsgUpdateResourceResponse{}, nil
}

func emptySDKContextForPrecompileTest() sdk.Context {
	return sdk.Context{}
}

func TestNormalizeErrorMapsResourceInternalErrorAsInternal(t *testing.T) {
	err := normalizeError(resourcetypes.ErrInternal.Wrap("bank keeper is not configured"))

	require.Error(t, err)
	// 资源模块内部依赖错误不能复用状态机错误码，否则前端会把节点配置故障当成租赁状态流转失败。
	require.Contains(t, err.Error(), "ORIGIN_INTERNAL_ERROR")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_STATE_TRANSITION")
}

func TestNormalizeErrorMapsRegistryInternalErrorAsInternal(t *testing.T) {
	err := normalizeError(registrytypes.ErrInternal.Wrap("failed to load params"))

	require.Error(t, err)
	// Registry 参数/状态缺失属于节点内部状态错误，EVM 调用方不应收到参数错误前缀。
	require.Contains(t, err.Error(), "ORIGIN_INTERNAL_ERROR")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_ARGUMENT")
}

func TestNormalizeErrorMapsRunInternalErrorAsInternal(t *testing.T) {
	err := normalizeError(runtypes.ErrInternal.Wrap("failed to load params"))

	require.Error(t, err)
	// Run 内部状态异常必须映射为内部错误，避免前端误判为用户 run 入参不合法。
	require.Contains(t, err.Error(), "ORIGIN_INTERNAL_ERROR")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_ARGUMENT")
}

func TestNormalizeErrorMapsBusinessAmountToDedicatedCode(t *testing.T) {
	err := normalizeError(runtypes.ErrInvalidAmount.Wrap("actual token cost exceeds max budget"))

	require.Error(t, err)
	require.Contains(t, err.Error(), "ORIGIN_INVALID_AMOUNT")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_ARGUMENT")
}

func TestNormalizeErrorMapsAlreadySettledToDedicatedCode(t *testing.T) {
	err := normalizeError(runtypes.ErrAlreadySettled.Wrap("run escrow has already reached a terminal settlement"))

	require.Error(t, err)
	// 重复结算与普通非法状态转换是不同的幂等语义；调用方必须能稳定识别“已经结算”，
	// 才能停止重试原交易，而不是把它误当成仍可通过调整状态修复的请求。
	require.Contains(t, err.Error(), "ORIGIN_ALREADY_SETTLED")
	require.NotContains(t, err.Error(), "ORIGIN_INVALID_STATE_TRANSITION")
}

func TestBech32ToEVMAddressRejectsNonTwentyByteAccounts(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	precompile := NewRunPrecompile(codec, nil, nil)
	shortAddress, err := codec.BytesToString(make([]byte, common.AddressLength-1))
	require.NoError(t, err)

	// Bech32 codec 能编码任意长度字节，但 EVM address 必须恰好 20 字节；
	// common.BytesToAddress 会静默左填充或截断，因此适配层必须在转换前显式拒绝非 20 字节账户。
	_, err = precompile.bech32ToEVMAddress(shortAddress)
	require.ErrorContains(t, err, "must decode to 20 bytes")
}

func TestActiveBusinessPrecompileRejectsPlatformTransactionOriginThroughProxy(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	precompile := NewRunPrecompile(codec, nil, nil)
	executor := common.HexToAddress("0x1111111111111111111111111111111111111111")
	proxy := common.HexToAddress("0x2222222222222222222222222222222222222222")
	executorBech32, err := codec.BytesToString(executor.Bytes())
	require.NoError(t, err)
	precompile.WithPlatformExecutorProvider(func(sdk.Context) []string {
		// 使用大写合法 Bech32 同时覆盖 provider 配置的规范化比较，不能只保护默认小写常量。
		return []string{strings.ToUpper(executorBech32)}
	})

	// 平台执行器可通过自己控制的代理合约让即时 msg.sender 变成代理地址；
	// 权限边界还必须检查交易 origin，否则“只做事实回写”的执行器仍能间接创建付费 Run。
	err = precompile.rejectPlatformExecutorActiveEVMCall(sdk.Context{}, executor, proxy, methodCreateAgentRun)
	require.ErrorContains(t, err, "ORIGIN_UNAUTHORIZED")

	ordinaryOrigin := common.HexToAddress("0x3333333333333333333333333333333333333333")
	require.NoError(t, precompile.rejectPlatformExecutorActiveEVMCall(sdk.Context{}, ordinaryOrigin, proxy, methodCreateAgentRun))
}

func TestResourcePrecompileSeparatesOfficialOperatorAndUserMethods(t *testing.T) {
	precompile := NewResourcePrecompile(addresscodec.NewBech32Codec("origins"), nil, nil)

	// 注册、更新、激活、取消和异常终止是 Resource Operator 的官方职责，不能被用户主动交易守卫拦截。
	require.False(t, precompile.activeMethods[methodRegisterResource])
	require.False(t, precompile.activeMethods[methodUpdateResource])
	require.False(t, precompile.activeMethods[methodActivateLease])
	require.False(t, precompile.activeMethods[methodCancelLease])
	require.False(t, precompile.activeMethods[methodTerminateLease])
	// 创建租约仍是用户本人主动授权，Operator 不得借官方身份替用户购买租约。
	require.True(t, precompile.activeMethods[methodCreateLease])
}
