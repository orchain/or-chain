package app

import (
	"fmt"

	"cosmossdk.io/core/address"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	precompilecommon "github.com/cosmos/evm/precompiles/common"
	govprecompile "github.com/cosmos/evm/precompiles/gov"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"

	"orchain/internal/platform"
)

// platformExecutorGovPrecompileGuard 在 Cosmos EVM 官方治理 precompile 外增加治理开关和平台执行器权限边界。
// 协议由 Admin Wallet 管理，治理预编译拒绝全部写方法；保留官方只读查询和内部权限辅助逻辑，
// 以后若通过软件升级开放社区治理，可以在不替换官方 precompile 的前提下恢复原有细粒度权限保护。
type platformExecutorGovPrecompileGuard struct {
	inner     corevm.PrecompiledContract
	codec     codec.Codec
	addrCdc   address.Codec
	providers platformExecutorAddressProvider
}

var _ corevm.PrecompiledContract = (*platformExecutorGovPrecompileGuard)(nil)

// Name 沿用官方治理预编译名称，满足 geth 1.17 新增的跟踪接口。
func (g platformExecutorGovPrecompileGuard) Name() string { return (govprecompile.Precompile{}).Name() }

func newPlatformExecutorGovPrecompileGuard(
	inner corevm.PrecompiledContract,
	cdc codec.Codec,
	addrCdc address.Codec,
	providers platformExecutorAddressProvider,
) *platformExecutorGovPrecompileGuard {
	return &platformExecutorGovPrecompileGuard{inner: inner, codec: cdc, addrCdc: addrCdc, providers: providers}
}

func (g platformExecutorGovPrecompileGuard) Address() common.Address {
	if g.inner == nil {
		// 纯权限测试不装载官方实现时仍返回协议固定地址；生产路径始终委托已验证的 inner 地址。
		return common.HexToAddress(evmtypes.GovPrecompileAddress)
	}
	return g.inner.Address()
}

func (g platformExecutorGovPrecompileGuard) RequiredGas(input []byte) uint64 {
	if g.inner == nil {
		// 生产装配会在启动时拒绝缺失的官方 Gov precompile；零值仅保留给纯权限单元测试，不能虚构 gas。
		return 0
	}
	return g.inner.RequiredGas(input)
}

func (g platformExecutorGovPrecompileGuard) Run(evm *corevm.EVM, contract *corevm.Contract, readonly bool) ([]byte, error) {
	if g.inner == nil {
		return returnGovernanceGuardError(evm, fmt.Errorf("ORIGIN_INTERNAL_ERROR: governance precompile guard has no inner precompile"))
	}
	if evm == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: governance precompile guard received nil EVM execution context")
	}
	if contract == nil {
		return returnGovernanceGuardError(evm, fmt.Errorf("ORIGIN_INTERNAL_ERROR: governance precompile guard received nil contract context"))
	}
	if g.isProtectedGovernanceMethod(contract.Input) {
		// EVM precompile 会在 EVM 内部直接调用 Gov MsgServer，不会再次进入 Cosmos Ante；
		// 必须在这里同步拒绝，才能保证原生钱包和 EVM 钱包都不能绕过“短期关闭治理”的规则。
		return returnGovernanceGuardError(evm, fmt.Errorf("ORIGIN_UNAUTHORIZED: community governance is disabled; protocol changes are controlled by the admin wallet"))
	}
	return g.inner.Run(evm, contract, readonly)
}

// rejectForbiddenProposalMessages 在官方 Gov precompile 保存提案前检查其 protoJSON 嵌套消息。
// 普通 EVM proposer 也可能提交 MsgEthereumTx 或以平台执行器为 granter 的 authz 消息；
// 提案通过后 x/gov 会直接经 MessageRouter 执行，不能依赖顶层 Ante，因此这里必须复用同一递归安全边界。
func (g platformExecutorGovPrecompileGuard) rejectForbiddenProposalMessages(
	ctx sdk.Context,
	contract *corevm.Contract,
	readonly bool,
) error {
	method, args, err := precompilecommon.SetupABI(govprecompile.ABI, contract, readonly, (govprecompile.Precompile{}).IsTransaction)
	if err != nil || method.Name != govprecompile.SubmitProposalMethod {
		// 畸形 calldata、readonly 写调用和其他方法交回官方 precompile 生成原生 ABI/写保护错误；
		// 只有官方解析同样成功的 submitProposal 才进入额外权限检查，避免改变兼容错误语义。
		return nil
	}
	if g.codec == nil {
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: governance precompile guard has no application codec")
	}
	proposal, _, err := govprecompile.NewMsgSubmitProposal(args, g.codec, g.addrCdc)
	if err != nil {
		// 官方实现会用相同构造器返回精确的 JSON、Coin 或 proposer 错误；失败输入不可能落库，直接委托即可。
		return nil
	}
	configuredExecutors := configuredPlatformExecutors(ctx, g.providers)
	traversal := &platformExecutorMessageTraversal{}
	if err := rejectPlatformExecutorActiveMsg(proposal, configuredExecutors, g.codec, 1, traversal); err != nil {
		return fmt.Errorf("ORIGIN_UNAUTHORIZED: governance proposal contains forbidden nested message: %w", err)
	}
	return nil
}

// returnGovernanceGuardError 把权限层错误转换成标准 EVM REVERT。
// 普通 Go error 会让解释器清空剩余 gas 且丢失钱包可解码的 reason；只有 nil EVM 的不可能运行时分支无法编码 revert。
func returnGovernanceGuardError(evm *corevm.EVM, err error) ([]byte, error) {
	if evm == nil {
		return nil, err
	}
	return precompilecommon.ReturnRevertError(evm, err)
}

func (g platformExecutorGovPrecompileGuard) isProtectedGovernanceMethod(input []byte) bool {
	if len(input) < 4 {
		return false
	}
	method, err := govprecompile.ABI.MethodById(input[:4])
	if err != nil {
		// 未知 selector 交给官方 precompile 生成原生 ABI 错误；权限层不改变其兼容错误语义。
		return false
	}
	// 直接复用官方 Gov precompile 的交易分类，避免 Cosmos EVM 升级新增治理写方法时，
	// Origins 手工 selector 清单未同步而默认放行平台执行器。
	return (govprecompile.Precompile{}).IsTransaction(method)
}

func (g platformExecutorGovPrecompileGuard) rejectPlatformExecutorAction(
	ctx sdk.Context,
	origin common.Address,
	caller common.Address,
	input []byte,
) error {
	if !g.isProtectedGovernanceMethod(input) {
		return nil
	}
	if g.addrCdc == nil {
		return fmt.Errorf("ORIGIN_INTERNAL_ERROR: governance precompile guard has no account address codec")
	}
	var configuredExecutors []string
	if g.providers != nil {
		configuredExecutors = g.providers(ctx)
	}
	identities := []struct {
		role    string
		address common.Address
	}{
		{role: "caller", address: caller},
		{role: "transaction origin", address: origin},
	}
	for index, identity := range identities {
		if index > 0 && identity.address == caller {
			continue
		}
		bech32Address, err := g.addrCdc.BytesToString(identity.address.Bytes())
		if err != nil {
			return fmt.Errorf("ORIGIN_INTERNAL_ERROR: convert governance %s address: %w", identity.role, err)
		}
		if !platform.IsConfiguredExecutorAddress(bech32Address, configuredExecutors...) {
			continue
		}
		// 同时检查 tx.origin 可阻断执行器借代理合约改变 msg.sender 后间接投票，普通用户与只读治理查询不受影响。
		return fmt.Errorf("ORIGIN_UNAUTHORIZED: platform executor %s (%s) cannot call an active governance precompile method", bech32Address, identity.role)
	}
	return nil
}
