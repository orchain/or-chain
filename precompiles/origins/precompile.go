package origins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"

	"cosmossdk.io/core/address"
	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	cmn "github.com/cosmos/evm/precompiles/common"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"

	"orchain/internal/amount"
	"orchain/internal/platform"
	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

const (
	methodRegisterAgent             = "registerAgent"
	methodUpdateAgent               = "updateAgent"
	methodRegisterWorkflow          = "registerWorkflow"
	methodUpdateWorkflow            = "updateWorkflow"
	methodCreateRunAuthorization    = "createRunAuthorization"
	methodUpdateRunAuthorization    = "updateRunAuthorization"
	methodSetPlatformRunCreation    = "setPlatformRunCreation"
	methodRevokeRunAuthorization    = "revokeRunAuthorization"
	methodCreateAgentRun            = "createAgentRun"
	methodCreateAgentRunFor         = "createAgentRunFor"
	methodCreateWorkflowRun         = "createWorkflowRun"
	methodUpdateRunStatus           = "updateRunStatus"
	methodRecordRunUsage            = "recordRunUsage"
	methodCompleteRunResult         = "completeRunResult"
	methodRegisterResource          = "registerResource"
	methodUpdateResource            = "updateResource"
	methodCreateLease               = "createLease"
	methodActivateLease             = "activateLease"
	methodCancelLease               = "cancelLease"
	methodTerminateLease            = "terminateLease"
	eventAgentRegistered            = "AgentRegistered"
	eventAgentUpdated               = "AgentUpdated"
	eventWorkflowRegistered         = "WorkflowRegistered"
	eventWorkflowUpdated            = "WorkflowUpdated"
	eventRunAuthorizationCreated    = "RunAuthorizationCreated"
	eventRunAuthorizationUpdated    = "RunAuthorizationUpdated"
	eventPlatformRunCreationUpdated = "PlatformRunCreationUpdated"
	eventRunAuthorizationRevoked    = "RunAuthorizationRevoked"
	eventRunCreated                 = "RunCreated"
	eventRunStatusUpdated           = "RunStatusUpdated"
	eventRunUsageCharged            = "RunUsageCharged"
	eventResourceRegistered         = "ResourceRegistered"
	eventResourceUpdated            = "ResourceUpdated"
	eventLeaseCreated               = "LeaseCreated"
	eventLeaseActivated             = "LeaseActivated"
	eventLeaseCancelled             = "LeaseCancelled"
	eventLeaseTerminated            = "LeaseTerminated"
	errCannotReceiveFunds           = "ORIGIN_INVALID_ARGUMENT: cannot receive funds, received: %s"
)

type KeeperSet struct {
	// 三个 MsgServer 是 precompile 到原生模块的唯一写入通道，避免复制一套业务状态机。
	Registry registrytypes.MsgServer
	Run      runtypes.MsgServer
	Resource resourcetypes.MsgServer

	// RunKeeper 用于 Run 失败或原子完成后读取最终快照，便于补充资金类 EVM log。
	RunKeeper RunKeeperForPrecompile
	// ResourceKeeper 用于写交易成功后读取最终 Resource/Lease 快照，保证 EVM log 与原生状态一致。
	ResourceKeeper interface {
		GetResourceListing(ctx context.Context, resourceID uint64) (resourcetypes.ResourceListing, error)
		GetLeaseRecord(ctx context.Context, leaseID uint64) (resourcetypes.LeaseRecord, error)
	}
}

// PlatformExecutorProvider 返回当前链上被视为平台执行器的地址集合。
// precompile 内部调用 MsgServer 时不会经过普通 Cosmos Msg 的 actor ante；
// 因此需要由 app 注入 run/resource Params 中的当前执行器，统一阻断这些账号发起用户主动业务方法。
type PlatformExecutorProvider func(ctx sdk.Context) []string

type Precompile struct {
	cmn.Precompile

	// abi 负责把 EVM calldata 解成 Go 参数，也负责把返回值和事件 data 按 Solidity ABI 重新打包。
	abi  abi.ABI
	name string
	// addrCdc 负责 EVM 20 字节地址和 Origins bech32 地址之间的确定性转换。
	addrCdc address.Codec
	keepers KeeperSet
	// readOnly 标记 ABI view 方法，供 gas 估算和 staticcall 写保护判断使用。
	readOnly map[string]bool
	// activeMethods 标记用户主动授权方法；平台执行器不得代替用户调用这些方法。
	// Resource 注册、更新、激活和异常终止属于官方 Operator 职责，因此不属于这里的用户主动方法。
	activeMethods map[string]bool
	// platformExecutors 由 app 注入当前 run/resource Params 中的执行器地址，用于覆盖治理改参后的 EVM 调用路径。
	platformExecutors PlatformExecutorProvider
	executors         map[string]func(sdk.Context, vm.StateDB, *vm.Contract, *abi.Method, []interface{}) ([]byte, error)
}

var _ vm.PrecompiledContract = (*Precompile)(nil)

// Name 满足 geth 1.17 的预编译接口，复用已有业务名称，例如 registry、run、resource。
func (p Precompile) Name() string { return p.name }

func NewRegistryPrecompile(addrCdc address.Codec, registry registrytypes.MsgServer) *Precompile {
	p := newPrecompile("registry", RegistryAddress, RegistryABI, addrCdc, KeeperSet{Registry: registry})
	p.markActiveMethods(methodRegisterAgent, methodUpdateAgent, methodRegisterWorkflow, methodUpdateWorkflow)
	p.executors = map[string]func(sdk.Context, vm.StateDB, *vm.Contract, *abi.Method, []interface{}) ([]byte, error){
		methodRegisterAgent:    p.registerAgent,
		methodUpdateAgent:      p.updateAgent,
		methodRegisterWorkflow: p.registerWorkflow,
		methodUpdateWorkflow:   p.updateWorkflow,
	}
	return p
}

func NewRunPrecompile(addrCdc address.Codec, run runtypes.MsgServer, runKeeper RunKeeperForPrecompile) *Precompile {
	p := newPrecompile("run", RunAddress, RunABI, addrCdc, KeeperSet{Run: run, RunKeeper: runKeeper})
	p.markActiveMethods(
		methodCreateRunAuthorization,
		methodUpdateRunAuthorization,
		methodSetPlatformRunCreation,
		methodRevokeRunAuthorization,
		methodCreateAgentRun,
		methodCreateWorkflowRun,
	)
	p.executors = map[string]func(sdk.Context, vm.StateDB, *vm.Contract, *abi.Method, []interface{}) ([]byte, error){
		methodCreateRunAuthorization: p.createRunAuthorization,
		methodUpdateRunAuthorization: p.updateRunAuthorization,
		methodSetPlatformRunCreation: p.setPlatformRunCreation,
		methodRevokeRunAuthorization: p.revokeRunAuthorization,
		methodCreateAgentRun:         p.createAgentRun,
		methodCreateAgentRunFor:      p.createAgentRunFor,
		methodCreateWorkflowRun:      p.createWorkflowRun,
		methodUpdateRunStatus:        p.updateRunStatus,
		methodRecordRunUsage:         p.recordRunUsage,
		methodCompleteRunResult:      p.completeRunResult,
	}
	return p
}

func NewResourcePrecompile(addrCdc address.Codec, resource resourcetypes.MsgServer, resourceKeeper interface {
	GetResourceListing(ctx context.Context, resourceID uint64) (resourcetypes.ResourceListing, error)
	GetLeaseRecord(ctx context.Context, leaseID uint64) (resourcetypes.LeaseRecord, error)
}) *Precompile {
	p := newPrecompile("resource", ResourceAddress, ResourceABI, addrCdc, KeeperSet{Resource: resource, ResourceKeeper: resourceKeeper})
	// 创建租约仍由用户主动授权；取消租约改由唯一 Resource Operator 在确认服务器未交付后执行，
	// 与激活和终止一样属于事实回写，不能继续放进平台执行器主动交易拦截清单。
	p.markActiveMethods(methodCreateLease)
	p.executors = map[string]func(sdk.Context, vm.StateDB, *vm.Contract, *abi.Method, []interface{}) ([]byte, error){
		methodRegisterResource: p.registerResource,
		methodUpdateResource:   p.updateResource,
		methodCreateLease:      p.createLease,
		methodActivateLease:    p.activateLease,
		methodCancelLease:      p.cancelLease,
		methodTerminateLease:   p.terminateLease,
	}
	return p
}

func newPrecompile(name string, contract common.Address, contractABI abi.ABI, addrCdc address.Codec, keepers KeeperSet) *Precompile {
	// 每个业务 precompile 共享同一个执行框架，只替换 ABI、固定地址和方法分发表。
	return &Precompile{
		Precompile: cmn.Precompile{
			KvGasConfig:          storetypes.KVGasConfig(),
			TransientKVGasConfig: storetypes.TransientGasConfig(),
			ContractAddress:      contract,
		},
		abi:           contractABI,
		name:          name,
		addrCdc:       addrCdc,
		keepers:       keepers,
		readOnly:      map[string]bool{},
		activeMethods: map[string]bool{},
		executors:     map[string]func(sdk.Context, vm.StateDB, *vm.Contract, *abi.Method, []interface{}) ([]byte, error){},
	}
}

func (p *Precompile) WithPlatformExecutorProvider(provider PlatformExecutorProvider) *Precompile {
	// provider 是执行器身份的唯一来源，生产装配必须从当前链 Params 读取；
	// 治理轮换后不能继续信任任何编译时或历史地址。
	p.platformExecutors = provider
	return p
}

func (p *Precompile) markActiveMethods(methods ...string) {
	for _, method := range methods {
		// activeMethods 是 precompile 级别的用户主动交易清单；
		// Run/Lease 事实回写以及 Resource 官方卖方管理方法故意不放入这里。
		p.activeMethods[method] = true
	}
}

// requireNativeMsgResponse 统一校验业务 MsgServer 的成功响应。
// gRPC 接口允许实现或中间件错误地返回 (nil, nil)；precompile 位于共识执行路径，
// 因此不能让创建方法解引用 nil 导致节点 panic，也不能让更新方法把 nil 响应误判为成功并生成 receipt log。
func requireNativeMsgResponse[T any](response *T, operation string) error {
	if response != nil {
		return nil
	}
	return fmt.Errorf("ORIGIN_INTERNAL_ERROR: %s returned nil response", operation)
}

func (p Precompile) setupABI(contract *vm.Contract, readOnly bool) (*abi.Method, []interface{}, error) {
	if len(contract.Input) < 4 {
		// Origins ABI 没有 fallback/receive，空输入和不足四字节的 selector 都只能是无效业务调用。
		return nil, nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid %s precompile calldata: selector requires 4 bytes", p.name)
	}
	if _, err := p.abi.MethodById(contract.Input[:4]); err != nil {
		// 先显式识别未知 selector，避免依赖库把原始 ABI 错误直接暴露成不稳定的 revert reason。
		return nil, nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid %s precompile selector: %w", p.name, err)
	}

	method, args, err := cmn.SetupABI(p.abi, contract, readOnly, func(method *abi.Method) bool {
		return !p.readOnly[method.Name]
	})
	if err != nil {
		if errors.Is(err, vm.ErrWriteProtection) {
			// staticcall 写保护是 EVM 标准执行错误，必须原样保留，不能误标为 calldata 参数错误。
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid %s precompile calldata: %w", p.name, err)
	}

	canonicalArgs, err := method.Inputs.Pack(args...)
	if err != nil {
		// 参数已经通过 ABI 解码，重新编码失败只能说明输入无法形成稳定调用；对合约调用方仍归类为无效 calldata。
		return nil, nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid %s precompile calldata: cannot canonicalize arguments: %w", p.name, err)
	}
	if !bytes.Equal(canonicalArgs, contract.Input[4:]) {
		// go-ethereum ABI 解码器会容忍缺失的动态参数尾部 padding；强制规范重编码相等，
		// 可阻断截断、重叠 offset、冗余尾部等非规范输入在不同客户端版本中产生分歧。
		return nil, nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid %s precompile calldata: arguments are truncated or non-canonical", p.name)
	}
	return method, args, nil
}

func (p Precompile) RequiredGas(input []byte) uint64 {
	if len(input) < 4 {
		return 0
	}

	method, err := p.abi.MethodById(input[:4])
	if err != nil {
		return 0
	}

	// view 方法只读状态，按只读路径估算 gas；写方法要按 NativeAction 可能触发的 KV 写入估算。
	return p.Precompile.RequiredGas(input, !p.readOnly[method.Name])
}

func (p Precompile) Run(evm *vm.EVM, contract *vm.Contract, readonly bool) ([]byte, error) {
	return p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
		// 委托调用的预编译上下文可能没有 value；管理写入仍受只读标记和调用者检查保护。
		if value := contract.Value(); value != nil && value.Sign() == 1 {
			// Origins 业务 precompile 都是 nonpayable 薄适配层，真实支付统一走 x/bank；
			// 直接接收 EVM msg.value 会让用户误转资产到固定 precompile 地址且难以找回，因此统一拒绝。
			return nil, fmt.Errorf(errCannotReceiveFunds, value.String())
		}

		// RunNativeAction 会把 EVM 执行环境包成 SDK context，下面的 MsgServer 调用因此与原生交易共用同一套状态机。
		method, args, err := p.setupABI(contract, readonly)
		if err != nil {
			return nil, err
		}

		exec, ok := p.executors[method.Name]
		if !ok {
			return nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: unknown %s precompile method %s", p.name, method.Name)
		}
		// 管理变更仅允许钱包直调，拒绝合约代调以及委托调用中被替换的执行地址。
		if p.Address() == AdminAddress && !p.readOnly[method.Name] && (contract.Caller() != evm.TxContext.Origin || contract.Address() != AdminAddress) {
			return nil, fmt.Errorf("ORIGIN_UNAUTHORIZED: direct admin call required")
		}
		if p.activeMethods[method.Name] {
			if err := p.rejectPlatformExecutorActiveEVMCall(ctx, evm.TxContext.Origin, contract.Caller(), method.Name); err != nil {
				return nil, err
			}
		}
		return exec(ctx, evm.StateDB, contract, method, args)
	})
}

func (p Precompile) rejectPlatformExecutorActiveEVMCall(ctx sdk.Context, origin, caller common.Address, methodName string) error {
	var configuredExecutors []string
	if p.platformExecutors != nil {
		configuredExecutors = p.platformExecutors(ctx)
	}
	identities := []struct {
		role    string
		address common.Address
	}{
		{role: "caller", address: caller},
		{role: "transaction origin", address: origin},
	}
	for index, identity := range identities {
		// 顶层 EOA 调用时 caller 与 tx.origin 相同；去重只减少一次 codec/provider 比较，不改变权限结果。
		if index > 0 && identity.address == caller {
			continue
		}
		bech32Address, err := p.evmAddressToBech32(identity.address)
		if err != nil {
			return err
		}
		if !platform.IsConfiguredExecutorAddress(bech32Address, configuredExecutors...) {
			continue
		}
		// 只检查 msg.sender 会被执行器控制的代理合约绕过；同时检查 tx.origin，确保平台账号不能间接发起主动业务。
		return fmt.Errorf("ORIGIN_UNAUTHORIZED: platform executor %s (%s) cannot call active %s precompile method %s", bech32Address, identity.role, p.name, methodName)
	}
	return nil
}

func (p Precompile) callerBech32(contract *vm.Contract) (string, error) {
	// EVM msg.sender 是 20 字节地址，原生模块使用 bech32 字符串；签名人映射必须在适配层统一完成。
	return p.evmAddressToBech32(contract.Caller())
}

func (p Precompile) evmAddressToBech32(addr common.Address) (string, error) {
	bech32, err := p.addrCdc.BytesToString(sdk.AccAddress(addr.Bytes()))
	if err != nil {
		return "", fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid evm address %s: %w", addr.Hex(), err)
	}
	return bech32, nil
}

func (p Precompile) bech32ToEVMAddress(value string) (common.Address, error) {
	bytes, err := p.addrCdc.StringToBytes(value)
	if err != nil {
		return common.Address{}, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: invalid bech32 address %s: %w", value, err)
	}
	if len(bytes) != common.AddressLength {
		// Cosmos 地址 codec 不强制账户字节长度，而 EVM 地址固定为 20 字节；
		// common.BytesToAddress 会静默截断或左填充，若用于 receipt log 会记录成另一个账户，因此必须 fail-closed。
		return common.Address{}, fmt.Errorf("ORIGIN_INTERNAL_ERROR: bech32 address %s must decode to %d bytes, got %d", value, common.AddressLength, len(bytes))
	}
	return common.BytesToAddress(bytes), nil
}

func bytes32Hex(value [32]byte) string {
	// 原生模块当前用字符串保存 hash；precompile 统一把 bytes32 转为 0x 前缀十六进制字符串。
	return "0x" + common.Bytes2Hex(value[:])
}

func uint256ToUORCoin(value *big.Int, field string) (sdk.Coin, error) {
	// ABI 金额保持 uint256，转入 sdk.Coin 后继续使用任意精度整数，禁止收窄为 uint64。
	if value == nil || value.Sign() < 0 || value.BitLen() > 256 {
		return sdk.Coin{}, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: %s must fit uint256", field)
	}
	return sdk.NewCoin(amount.BaseDenom, sdkmath.NewIntFromBigInt(value)), nil
}

func uorCoinAt(args []interface{}, index int, field string) (sdk.Coin, error) {
	value, ok := args[index].(*big.Int)
	if !ok {
		return sdk.Coin{}, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: %s must be uint256", field)
	}
	return uint256ToUORCoin(value, field)
}

func uint64ToInt64(value uint64, field string) (int64, error) {
	if value > math.MaxInt64 {
		return 0, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: %s must fit int64", field)
	}
	return int64(value), nil
}

func (p Precompile) emitEvent(ctx sdk.Context, stateDB vm.StateDB, eventName string, topics []common.Hash, dataArgs ...interface{}) error {
	// precompile 写入的是 EVM receipt log，和 SDK EventManager 事件并行存在，方便以太坊工具链订阅。
	event, ok := p.abi.Events[eventName]
	if !ok {
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: event %s not found", eventName)
	}

	data, err := event.Inputs.NonIndexed().Pack(dataArgs...)
	if err != nil {
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: pack event %s: %w", eventName, err)
	}

	allTopics := make([]common.Hash, 0, 1+len(topics))
	allTopics = append(allTopics, event.ID)
	allTopics = append(allTopics, topics...)
	stateDB.AddLog(&ethtypes.Log{
		Address:     p.Address(),
		Topics:      allTopics,
		Data:        data,
		BlockNumber: uint64(ctx.BlockHeight()), // 区块高度来自 SDK context，正常运行不会超过 uint64。
	})
	return nil
}

func addressTopic(addr common.Address) common.Hash {
	return common.BytesToHash(addr.Bytes())
}

func uint64Topic(value uint64) common.Hash {
	return common.BigToHash(new(big.Int).SetUint64(value))
}

func normalizeError(err error) error {
	if err == nil {
		return nil
	}

	// 合约侧只能看到 revert 原因字符串，因此把模块哨兵错误映射成稳定的 ORIGIN_* 前缀。
	switch {
	case registrytypes.ErrUnauthorized.Is(err),
		runtypes.ErrUnauthorized.Is(err),
		resourcetypes.ErrUnauthorized.Is(err):
		return fmt.Errorf("ORIGIN_UNAUTHORIZED: %w", err)
	case runtypes.ErrInsufficientBalance.Is(err),
		resourcetypes.ErrInsufficientBalance.Is(err):
		return fmt.Errorf("ORIGIN_INSUFFICIENT_FUNDS: %w", err)
	case registrytypes.ErrAgentNotFound.Is(err),
		registrytypes.ErrWorkflowNotFound.Is(err),
		runtypes.ErrRunNotFound.Is(err),
		resourcetypes.ErrResourceNotFound.Is(err),
		resourcetypes.ErrLeaseNotFound.Is(err):
		return fmt.Errorf("ORIGIN_NOT_FOUND: %w", err)
	case runtypes.ErrAlreadySettled.Is(err):
		// 重复结算是幂等终态，不等同于一般状态机错误；专用错误码让钱包/后端停止重试已完成的资金操作。
		return fmt.Errorf("ORIGIN_ALREADY_SETTLED: %w", err)
	case runtypes.ErrInvalidState.Is(err),
		resourcetypes.ErrInvalidState.Is(err):
		return fmt.Errorf("ORIGIN_INVALID_STATE_TRANSITION: %w", err)
	case registrytypes.ErrInvalidAmount.Is(err),
		runtypes.ErrInvalidAmount.Is(err),
		resourcetypes.ErrInvalidAmount.Is(err):
		return fmt.Errorf("ORIGIN_INVALID_AMOUNT: %w", err)
	case registrytypes.ErrInvalidRequest.Is(err),
		runtypes.ErrInvalidRequest.Is(err),
		resourcetypes.ErrInvalidRequest.Is(err),
		registrytypes.ErrInvalidSigner.Is(err),
		runtypes.ErrInvalidSigner.Is(err),
		resourcetypes.ErrInvalidSigner.Is(err):
		return fmt.Errorf("ORIGIN_INVALID_ARGUMENT: %w", err)
	case registrytypes.ErrOverflow.Is(err),
		runtypes.ErrOverflow.Is(err),
		resourcetypes.ErrOverflow.Is(err):
		return fmt.Errorf("ORIGIN_INVALID_ARGUMENT: %w", err)
	case registrytypes.ErrInternal.Is(err),
		runtypes.ErrInternal.Is(err),
		resourcetypes.ErrInternal.Is(err):
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: %w", err)
	default:
		// SDK collection 等底层错误没有稳定业务码时，统一归为内部异常并保留原始错误原因。
		_, _, log := errorsmod.ABCIInfo(err, false)
		if log != "" {
			return fmt.Errorf("ORIGIN_INTERNAL_ERROR: %s", log)
		}
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: %w", err)
	}
}
