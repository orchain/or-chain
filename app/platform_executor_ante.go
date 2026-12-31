package app

import (
	"bytes"
	"reflect"
	"strings"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	anteinterfaces "github.com/cosmos/evm/ante/interfaces"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"

	"orchain/internal/platform"
	originsprecompile "orchain/precompiles/origins"
	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

type platformExecutorAddressProvider func(ctx sdk.Context) []string

const (
	// platformExecutorMaxMessageDepthExclusive 与 Cosmos EVM AuthzLimiter 的 maxNestedMsgs=7 保持单分支一致：
	// 根消息从 level=1 开始，level=6 仍可执行，进入 level=7 时拒绝。
	platformExecutorMaxMessageDepthExclusive = 7
	// platformExecutorMaxTraversedMessages 限制整笔交易中本保护层检查的消息节点总数。
	// 1024 足够承载正常治理批次，同时把前置 Any 解包和 signer 提取成本限定为确定性的 O(1024)。
	platformExecutorMaxTraversedMessages = 1024
)

// platformExecutorMessageTraversal 保存一笔交易共享的递归遍历预算。
// 层级按每条分支传值，节点数则跨顶层消息和兄弟分支共享，避免宽树绕过单分支深度限制。
type platformExecutorMessageTraversal struct {
	visited int
}

// enter 在处理消息之前同时执行深度和总节点数检查。
func (traversal *platformExecutorMessageTraversal) enter(level int) error {
	if level >= platformExecutorMaxMessageDepthExclusive {
		return sdkerrors.ErrInvalidRequest.Wrapf(
			"platform executor message nesting depth must be less than %d, got %d",
			platformExecutorMaxMessageDepthExclusive,
			level,
		)
	}
	traversal.visited++
	if traversal.visited > platformExecutorMaxTraversedMessages {
		return sdkerrors.ErrInvalidRequest.Wrapf(
			"platform executor message traversal budget exceeded: maximum %d nodes",
			platformExecutorMaxTraversedMessages,
		)
	}
	return nil
}

// reserveChildren 在 Any 解包前检查直属子消息数量，防止超宽容器先消耗无界 CPU 再触发逐节点预算。
func (traversal *platformExecutorMessageTraversal) reserveChildren(count int) error {
	remaining := platformExecutorMaxTraversedMessages - traversal.visited
	if count > remaining {
		return sdkerrors.ErrInvalidRequest.Wrapf(
			"platform executor message traversal budget exceeded: %d child messages with only %d nodes remaining",
			count,
			remaining,
		)
	}
	return nil
}

// transactionSignerReader 是 Cosmos SDK 真实签名交易暴露的最小 signer 接口。
// 只依赖 GetSigners，避免把 Ante 权限边界绑定到具体 Tx 实现，同时覆盖原生和 Cosmos EVM 两类交易。
type transactionSignerReader interface {
	GetSigners() ([][]byte, error)
}

// newPlatformExecutorAnteHandler 在 Cosmos EVM 官方 ante 外层增加平台执行器边界兜底。
// 模块 MsgServer 已经覆盖 CLI/gRPC 与 EVM precompile 的业务写入口；
// 这里专门覆盖 gov Vote、authz.MsgExec 这类不属于业务模块 keeper 的普通 Cosmos 交易。
func newPlatformExecutorAnteHandler(next sdk.AnteHandler, providers ...platformExecutorAddressProvider) sdk.AnteHandler {
	// 纯单元测试中允许不装 codec，但任何 authz 路径都会 fail-closed；生产装配必须调用带 codec 的构造器。
	return newPlatformExecutorAnteHandlerWithCodec(next, nil, providers...)
}

// newPlatformExecutorAnteHandlerWithCodec 创建不含 Admin 例外的保护层，供独立权限测试复用。
// Codec 用于提取 authz 嵌套消息的真实 granter；生产另行传入动态 Admin 回调。
func newPlatformExecutorAnteHandlerWithCodec(next sdk.AnteHandler, cdc codec.Codec, providers ...platformExecutorAddressProvider) sdk.AnteHandler {
	return newPlatformExecutorAnteHandlerWithAdmin(next, cdc, nil, providers...)
}

// newPlatformExecutorAnteHandlerWithAdmin 只为链上当前管理身份增加精确的直签例外。
// 回调不参与 authz/ICA 或 EVM selector 判断，避免管理权限扩大执行器的其他能力。
func newPlatformExecutorAnteHandlerWithAdmin(next sdk.AnteHandler, cdc codec.Codec, allowAdmin func(sdk.Context, sdk.Msg, string) bool, providers ...platformExecutorAddressProvider) sdk.AnteHandler {
	return func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		configuredExecutors := configuredPlatformExecutors(ctx, providers...)
		if err := rejectPlatformExecutorFeegrantUse(tx, cdc, configuredExecutors); err != nil {
			return ctx, err
		}
		if err := rejectPlatformExecutorSetCodeAuthorizations(tx, configuredExecutors); err != nil {
			return ctx, err
		}
		if err := rejectPlatformExecutorSignerScope(tx, configuredExecutors, func(msg sdk.Msg, signer string) bool {
			return allowAdmin != nil && allowAdmin(ctx, msg, signer)
		}); err != nil {
			return ctx, err
		}
		traversal := &platformExecutorMessageTraversal{}
		for _, msg := range tx.GetMsgs() {
			if err := rejectPlatformExecutorActiveMsg(msg, configuredExecutors, cdc, 1, traversal); err != nil {
				return ctx, err
			}
		}
		return next(ctx, tx, simulate)
	}
}

// rejectPlatformExecutorFeegrantUse 阻断普通账户消耗平台执行器历史 feegrant allowance。
// Cosmos SDK 的 GetSigners 只包含消息 signer 和显式 fee payer，不包含 FeeGranter；
// 因此必须在默认 signer 白名单之外单独保护执行器为链下事实回写预留的 gas 余额。
func rejectPlatformExecutorFeegrantUse(tx sdk.Tx, cdc codec.Codec, configuredExecutors []string) error {
	if tx == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("transaction is nil")
	}
	feePayer, feeGranter, protoMetadata, err := readProtoFeegrantAddresses(tx, cdc)
	if err != nil {
		return err
	}
	if !protoMetadata {
		feeTx, ok := tx.(sdk.FeeTx)
		if !ok {
			// 最小单元测试交易和部分只读包装不一定实现 FeeTx；生产解码交易会由后续官方 Ante 强制校验该接口。
			return nil
		}
		feePayer, feeGranter, err = safelyReadFeeTxAddresses(feeTx)
		if err != nil {
			return err
		}
	}
	if len(feeGranter) == 0 || bytes.Equal(feeGranter, feePayer) {
		// granter 与 payer 相等时 SDK 不调用 UseGrantedFees，只从本人账户扣费；执行器本人仍由 signer 事实白名单约束。
		return nil
	}
	bech32Granter, err := sdk.Bech32ifyAddressBytes("origins", feeGranter)
	if err != nil {
		return sdkerrors.ErrInvalidAddress.Wrapf("encode feegrant granter: %v", err)
	}
	if platform.IsConfiguredExecutorAddress(bech32Granter, configuredExecutors...) {
		return sdkerrors.ErrUnauthorized.Wrapf(
			"platform executor %s cannot pay fees through feegrant for payer %X",
			bech32Granter,
			feePayer,
		)
	}
	return nil
}

// readProtoFeegrantAddresses 从 SDK 标准交易的原始 AuthInfo.Fee 字符串安全解析 payer/granter。
// 标准 wrapper 的 FeePayer/FeeGranter 遇非法 Bech32 会 panic，且空 signer 默认 payer 会访问 signers[0]；
// 本保护层位于官方 ValidateBasic 之前，所以生产路径必须绕过这两个会 panic 的便利方法。
func readProtoFeegrantAddresses(tx sdk.Tx, cdc codec.Codec) (feePayer, feeGranter []byte, handled bool, err error) {
	provider, ok := tx.(anteinterfaces.ProtoTxProvider)
	if !ok {
		return nil, nil, false, nil
	}
	protoTx := provider.GetProtoTx()
	if protoTx == nil || protoTx.AuthInfo == nil || protoTx.AuthInfo.Fee == nil {
		return nil, nil, true, sdkerrors.ErrInvalidRequest.Wrap("transaction fee metadata is missing")
	}
	rawFee := protoTx.AuthInfo.Fee
	if rawFee.Granter == "" {
		return nil, nil, true, nil
	}
	if cdc == nil {
		return nil, nil, true, sdkerrors.ErrInvalidRequest.Wrap("application codec is required to decode feegrant metadata")
	}
	addressCodec := cdc.InterfaceRegistry().SigningContext().AddressCodec()
	feeGranter, err = addressCodec.StringToBytes(rawFee.Granter)
	if err != nil {
		return nil, nil, true, sdkerrors.ErrInvalidAddress.Wrapf("decode feegrant granter: %v", err)
	}
	if rawFee.Payer != "" {
		feePayer, err = addressCodec.StringToBytes(rawFee.Payer)
		if err != nil {
			return nil, nil, true, sdkerrors.ErrInvalidAddress.Wrapf("decode fee payer: %v", err)
		}
		return feePayer, feeGranter, true, nil
	}

	// 未显式填写 payer 时，SDK 以首个 signer 为付款人；空 signer 交易必须返回错误，不能索引空切片。
	signerTx, ok := tx.(transactionSignerReader)
	if !ok {
		return nil, nil, true, sdkerrors.ErrInvalidRequest.Wrap("transaction does not expose signers for default fee payer")
	}
	signers, signerErr := signerTx.GetSigners()
	if signerErr != nil {
		return nil, nil, true, sdkerrors.ErrInvalidRequest.Wrapf("read default fee payer signer: %v", signerErr)
	}
	if len(signers) == 0 {
		return nil, nil, true, sdkerrors.ErrInvalidRequest.Wrap("transaction has fee granter but no fee payer or signer")
	}
	return signers[0], feeGranter, true, nil
}

// safelyReadFeeTxAddresses 为非标准测试/兼容交易提供窄 recover 边界。
// 生产 SDK wrapper 会走上面的原始 protobuf 分支；这里仍需把第三方 FeeTx 实现的 panic 转成共识确定性错误，避免节点进程退出。
func safelyReadFeeTxAddresses(feeTx sdk.FeeTx) (feePayer, feeGranter []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			feePayer = nil
			feeGranter = nil
			err = sdkerrors.ErrInvalidRequest.Wrapf("read feegrant metadata: %v", recovered)
		}
	}()
	feeGranter = feeTx.FeeGranter()
	if len(feeGranter) == 0 {
		return nil, nil, nil
	}
	feePayer = feeTx.FeePayer()
	return feePayer, feeGranter, nil
}

// rejectPlatformExecutorSetCodeAuthorizations 阻断普通 sponsor 代平台执行器提交 EIP-7702 账户代码授权。
// SetCodeTx 的外层 signer 可以是任意付费账户，authorization authority 才是被修改代码的 EOA；
// 因此该检查必须扫描所有 EVM 消息，不能只在“外层 signer 是执行器”分支里判断交易类型。
func rejectPlatformExecutorSetCodeAuthorizations(tx sdk.Tx, configuredExecutors []string) error {
	if tx == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("transaction is nil")
	}
	for _, msg := range tx.GetMsgs() {
		evmMessage, ok := msg.(*evmtypes.MsgEthereumTx)
		if !ok || evmMessage == nil {
			continue
		}
		transaction := evmMessage.AsTransaction()
		if transaction == nil {
			continue
		}
		for _, authorization := range transaction.SetCodeAuthorizations() {
			authority, err := authorization.Authority()
			if err != nil {
				// Cosmos EVM 官方状态转换会逐项忽略签名无法恢复的 authorization；
				// 无效签名不可能修改任何执行器 EOA，因此这里保持相同语义继续检查下一项，不能提前改变普通用户交易结果。
				continue
			}
			bech32Authority, err := sdk.Bech32ifyAddressBytes("origins", authority.Bytes())
			if err != nil {
				return sdkerrors.ErrInvalidAddress.Wrapf("encode EIP-7702 authorization authority: %v", err)
			}
			if platform.IsConfiguredExecutorAddress(bech32Authority, configuredExecutors...) && authorization.Address != (common.Address{}) {
				return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s cannot authorize EIP-7702 account code delegation", bech32Authority)
			}
			// 零 delegation 地址只会清除 authority EOA 已安装的代码，不会扩大权限；
			// 必须允许该恢复路径，否则升级前已经存在的危险 delegation 将无法从固定执行器地址移除。
		}
	}
	return nil
}

// rejectPlatformExecutorSignerScope 对平台执行器采用“默认拒绝、事实回写白名单”策略。
// 只枚举 CreateRun/Vote 等黑名单会遗漏 Bank、Staking、Feegrant、IBC 或未来新增模块；
// 真实 signer 属于平台执行器时，每条消息必须是允许的事实回写，或通过当前管理身份校验的直签消息。
func rejectPlatformExecutorSignerScope(tx sdk.Tx, configuredExecutors []string, allowAdmin func(sdk.Msg, string) bool) error {
	if tx == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("transaction is nil")
	}
	signerTx, ok := tx.(transactionSignerReader)
	if !ok {
		return sdkerrors.ErrInvalidRequest.Wrap("transaction does not expose signers")
	}
	signers, err := signerTx.GetSigners()
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to read transaction signers: %v", err)
	}
	messages := tx.GetMsgs()
	for _, signerBytes := range signers {
		signer, err := sdk.Bech32ifyAddressBytes("origins", signerBytes)
		if err != nil {
			return sdkerrors.ErrInvalidAddress.Wrapf("encode transaction signer: %v", err)
		}
		if !platform.IsConfiguredExecutorAddress(signer, configuredExecutors...) {
			continue
		}
		if len(messages) == 0 {
			return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s cannot sign an empty transaction", signer)
		}
		for _, msg := range messages {
			if isAllowedPlatformExecutorFactMessage(msg, signer) {
				continue
			}
			// 必须逐条核对消息 signer 与当前管理身份；同笔交易中的其他消息继续默认拒绝。
			if allowAdmin != nil && allowAdmin(msg, signer) {
				continue
			}
			return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s may only sign approved direct Run/Lease messages, got %s", signer, sdk.MsgTypeURL(msg))
		}
	}
	return nil
}

// isAllowedPlatformExecutorFactMessage 判断一条消息是否属于执行器明确允许的最小业务集合。
// 除既有事实回写外，只增加用户已在 Run 授权中单独控制的 Agent Run 代建入口；
// EVM 路径仍必须直接发往 0902/0903 且 selector 精确匹配，代理合约、合约创建、转账 value 和其他 ABI 方法全部拒绝。
func isAllowedPlatformExecutorFactMessage(msg sdk.Msg, signer string) bool {
	if isAllowedPlatformExecutorNativeFactMessage(msg, signer) {
		return true
	}
	if typed, ok := msg.(*evmtypes.MsgEthereumTx); ok {
		return isAllowedPlatformExecutorEVMFactMessage(typed)
	}
	return false
}

// isAllowedPlatformExecutorNativeFactMessage 判断原生消息是否为执行器本人直接签署的事实回写。
// 单独提供 native helper 供 ICA Host 使用，因为 ICA 路径缺少 Cosmos EVM Ante，不能放行 ABI 等价的 EVM 消息。
func isAllowedPlatformExecutorNativeFactMessage(msg sdk.Msg, signer string) bool {
	// Bech32 允许整串大写与整串小写表示同一账户；signer 是 Codec 输出的 canonical 文本，
	// 消息字段仍可能保留合法大写输入，因此用 Unicode 安全的大小写等价比较身份。混合大小写会在模块 canonicalAddress 校验中继续被拒绝。
	sameOperator := func(operator string) bool { return strings.EqualFold(operator, signer) }
	switch typed := msg.(type) {
	case *runtypes.MsgCreateAgentRunFor:
		// Ante 只确认当前受保护执行器本人直接签名；用户是否允许代建、授权状态和余额由 Run Keeper 再次强制校验。
		return typed != nil && sameOperator(typed.Operator)
	case *runtypes.MsgUpdateRunStatus:
		return typed != nil && sameOperator(typed.Operator)
	case *runtypes.MsgRecordRunUsage:
		// Token 每轮累计用量属于执行器事实回写；金额仍由链上 Run 价格快照计算，
		// 因而放行该消息不会赋予执行器任意扣款、改 payee 或选择授权的能力。
		return typed != nil && sameOperator(typed.Operator)
	case *runtypes.MsgCompleteRunResult:
		return typed != nil && sameOperator(typed.Operator)
	case *resourcetypes.MsgActivateLease:
		return typed != nil && sameOperator(typed.Operator)
	case *resourcetypes.MsgCancelLease:
		// creator 保留为 Protobuf signer 字段以兼容现有客户端，
		// 但 Keeper 会把它按当前 Resource Operator 校验，而不是按 Lease.lessee 校验。
		return typed != nil && sameOperator(typed.Creator)
	case *resourcetypes.MsgTerminateLease:
		return typed != nil && sameOperator(typed.Operator)
	case *resourcetypes.MsgRegisterResource:
		// Resource Operator 同时是唯一官方卖方；Keeper 仍会再次校验它等于当前 Params 中的默认 Operator。
		return typed != nil && sameOperator(typed.Creator)
	case *resourcetypes.MsgUpdateResource:
		return typed != nil && sameOperator(typed.Creator)
	default:
		return false
	}
}

// isAllowedPlatformExecutorEVMFactMessage 校验 Cosmos EVM 交易只调用业务 precompile 的事实写回 selector。
func isAllowedPlatformExecutorEVMFactMessage(msg *evmtypes.MsgEthereumTx) bool {
	if msg == nil {
		return false
	}
	transaction := msg.AsTransaction()
	if transaction == nil || transaction.To() == nil || transaction.Value() == nil || transaction.Value().Sign() != 0 {
		return false
	}
	switch transaction.Type() {
	case gethtypes.LegacyTxType, gethtypes.AccessListTxType, gethtypes.DynamicFeeTxType:
		// 这三类普通调用交易只携带 fee/access-list，不会在 calldata 执行前修改其他账户代码。
	default:
		// EIP-7702 SetCodeTx 会先应用 authorization list，再调用 0902/0903；
		// 即使 to/value/selector 看似合法，也已夹带事实回写之外的共识状态变更，必须默认拒绝。Blob 等非必要新类型同样 fail-closed。
		return false
	}
	input := transaction.Data()
	if len(input) < 4 {
		return false
	}
	switch *transaction.To() {
	case originsprecompile.RunAddress:
		method, err := originsprecompile.RunABI.MethodById(input[:4])
		return err == nil && (method.Name == "createAgentRunFor" ||
			method.Name == "updateRunStatus" ||
			method.Name == "recordRunUsage" ||
			method.Name == "completeRunResult")
	case originsprecompile.ResourceAddress:
		method, err := originsprecompile.ResourceABI.MethodById(input[:4])
		// Resource Operator 兼任唯一官方卖方，因此可直接管理目录并回写履约状态；
		// cancelLease 现在属于服务器交付前的受控退款事实，只有 createLease 仍是 lessee 的用户主动权。
		return err == nil && (method.Name == "registerResource" ||
			method.Name == "updateResource" ||
			method.Name == "activateLease" ||
			method.Name == "cancelLease" ||
			method.Name == "terminateLease")
	default:
		return false
	}
}

// rejectPlatformExecutorActiveMsg 拒绝平台执行器签署或通过 authz 执行用户主动消息。
// Run Operator 只做事实回写，Resource Operator 额外承担唯一官方卖方职责；
// 因此 CreateRun、CreateLease、Vote 等用户主动授权消息仍不能由这些账号发起；
// CancelLease 已收紧为 Resource Operator 对“服务器尚未交付”的受控事实回写，不再属于本清单。
func rejectPlatformExecutorActiveMsg(
	msg sdk.Msg,
	configuredExecutors []string,
	cdc codec.Codec,
	level int,
	traversal *platformExecutorMessageTraversal,
) error {
	if traversal == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("platform executor message traversal is not configured")
	}
	if err := traversal.enter(level); err != nil {
		return err
	}
	if isNilSDKMessage(msg) {
		return sdkerrors.ErrInvalidRequest.Wrap("platform executor message is nil")
	}
	if _, ok := msg.(*evmtypes.MsgEthereumTx); ok && level > 1 {
		// gov/authz 的 MessageRouter 会直接执行嵌套消息，不会重新进入 Cosmos EVM 的签名、费用、gas 与 EIP-7702 Ante；
		// 嵌套 protobuf From 可被伪造，所以 EVM 交易必须保持顶层专用并统一 fail-closed。
		return sdkerrors.ErrUnauthorized.Wrapf("nested EVM transaction %s is not allowed", sdk.MsgTypeURL(msg))
	}
	if cancel, ok := msg.(*resourcetypes.MsgCancelLease); ok && level > 1 &&
		platform.IsConfiguredExecutorAddress(cancel.Creator, configuredExecutors...) {
		// CancelLease 的 creator 现在代表 Resource Operator。gov/authz 执行嵌套消息时不会重新验证该账户签名，
		// 因此只允许顶层直签路径，拒绝普通提案人或 grantee 伪造 Operator 后触发退款。
		return sdkerrors.ErrUnauthorized.Wrapf(
			"platform executor %s cannot be forged in nested lease cancellation %s",
			cancel.Creator,
			sdk.MsgTypeURL(msg),
		)
	}
	if exec, ok := msg.(*authz.MsgExec); ok {
		return rejectPlatformExecutorAuthzExec(exec, configuredExecutors, cdc, level, traversal)
	}
	for _, actor := range activeUserMsgActors(msg) {
		if !platform.IsConfiguredExecutorAddress(actor, configuredExecutors...) {
			continue
		}
		return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s cannot sign active user message %s", actor, sdk.MsgTypeURL(msg))
	}

	if proposal, ok := msg.(*govv1.MsgSubmitProposal); ok {
		// x/gov v1 通过模块 authority 路由执行提案消息，同样不会为嵌套 EVM 重跑官方 Ante。
		return rejectPlatformExecutorGovProposal(proposal, configuredExecutors, cdc, level, traversal)
	}
	return nil
}

// rejectPlatformExecutorGovProposal 递归检查 x/gov v1 提案通过后由模块路由直接执行的消息。
func rejectPlatformExecutorGovProposal(
	msg *govv1.MsgSubmitProposal,
	configuredExecutors []string,
	cdc codec.Codec,
	level int,
	traversal *platformExecutorMessageTraversal,
) error {
	if err := traversal.reserveChildren(len(msg.Messages)); err != nil {
		return err
	}
	nestedMsgs, err := msg.GetMsgs()
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to unpack governance proposal messages: %v", err)
	}
	for _, nestedMsg := range nestedMsgs {
		if err := rejectPlatformExecutorActiveMsg(nestedMsg, configuredExecutors, cdc, level+1, traversal); err != nil {
			return err
		}
	}
	return nil
}

// rejectPlatformExecutorAuthzExec 处理 authz 代执行路径。
// authz.MsgExec 的 signer 是 grantee；若平台执行器作为 grantee 执行 CreateRun/Vote 等嵌套消息，
// 即使嵌套消息里的 buyer/voter 是普通用户，也属于“平台代用户主动授权交易”，必须在 ante 阶段拒绝。
func rejectPlatformExecutorAuthzExec(
	msg *authz.MsgExec,
	configuredExecutors []string,
	cdc codec.Codec,
	level int,
	traversal *platformExecutorMessageTraversal,
) error {
	if err := traversal.reserveChildren(len(msg.Msgs)); err != nil {
		return err
	}
	nestedMsgs, err := msg.GetMessages()
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("failed to unpack authz messages: %v", err)
	}

	granteeIsExecutor := platform.IsConfiguredExecutorAddress(msg.Grantee, configuredExecutors...)
	if granteeIsExecutor {
		// 外层 MsgExec 的真实签名者是 grantee；平台执行器只能本人直签事实消息，不能通过 authz 执行任何嵌套动作。
		return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s cannot execute messages via authz", msg.Grantee)
	}
	for _, nestedMsg := range nestedMsgs {
		if err := rejectPlatformExecutorActiveMsg(nestedMsg, configuredExecutors, cdc, level+1, traversal); err != nil {
			return err
		}
		if err := rejectPlatformExecutorAuthzGranter(nestedMsg, configuredExecutors, cdc); err != nil {
			return err
		}
	}
	return nil
}

// isNilSDKMessage 识别装在 sdk.Msg 接口中的 typed-nil 指针，避免随后 type switch 解引用并触发节点 panic。
func isNilSDKMessage(msg sdk.Msg) bool {
	if msg == nil {
		return true
	}
	value := reflect.ValueOf(msg)
	return value.Kind() == reflect.Ptr && value.IsNil()
}

// rejectPlatformExecutorAuthzGranter 使用 protobuf signer 注解提取嵌套消息的 granter，并拒绝平台执行器被普通 grantee 代签。
func rejectPlatformExecutorAuthzGranter(msg sdk.Msg, configuredExecutors []string, cdc codec.Codec) error {
	if msg == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("authz nested message is nil")
	}
	if cdc == nil {
		// 手写 actor 清单无法覆盖 Bank/Staking/IBC 和未来模块；没有通用 signer 提取器时必须关闭 authz 路径，而不是退回黑名单。
		return sdkerrors.ErrInvalidRequest.Wrap("authz signer codec is not configured")
	}
	signers, _, err := cdc.GetMsgV1Signers(msg)
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("extract authz nested message signers: %v", err)
	}
	for _, signerBytes := range signers {
		signer, err := sdk.Bech32ifyAddressBytes("origins", signerBytes)
		if err != nil {
			return sdkerrors.ErrInvalidAddress.Wrapf("encode authz granter: %v", err)
		}
		if platform.IsConfiguredExecutorAddress(signer, configuredExecutors...) {
			return sdkerrors.ErrUnauthorized.Wrapf("platform executor %s cannot be an authz granter for %s", signer, sdk.MsgTypeURL(msg))
		}
	}
	return nil
}

// activeUserMsgActors 返回用户主动消息的全部业务发起人字段。
// 这里仅列出需要检查发起人身份的用户业务消息；参数治理类 MsgUpdateParams 不在其中，
// 因为它们由 gov module authority 驱动，不应被误判成普通用户主动交易。返回切片是为了完整覆盖
// 统一检查消息返回的全部 actor，避免未来新增多主体消息时漏检。
func activeUserMsgActors(msg sdk.Msg) []string {
	switch typed := msg.(type) {
	case *registrytypes.MsgRegisterAgent:
		return []string{typed.Creator}
	case *registrytypes.MsgUpdateAgent:
		return []string{typed.Creator}
	case *registrytypes.MsgRegisterWorkflow:
		return []string{typed.Creator}
	case *registrytypes.MsgUpdateWorkflow:
		return []string{typed.Creator}
	case *resourcetypes.MsgCreateLease:
		return []string{typed.Creator}
	case *runtypes.MsgCreateAgentRun:
		return []string{typed.Creator}
	case *runtypes.MsgCreateWorkflowRun:
		return []string{typed.Creator}
	case *runtypes.MsgCreateRunAuthorization:
		return []string{typed.Owner}
	case *runtypes.MsgUpdateRunAuthorization:
		return []string{typed.Owner}
	case *runtypes.MsgRevokeRunAuthorization:
		return []string{typed.Owner}
	case *govv1.MsgSubmitProposal:
		return []string{typed.Proposer}
	case *govv1.MsgDeposit:
		return []string{typed.Depositor}
	case *govv1.MsgVote:
		return []string{typed.Voter}
	case *govv1.MsgVoteWeighted:
		return []string{typed.Voter}
	case *govv1.MsgCancelProposal:
		return []string{typed.Proposer}
	case *govv1beta1.MsgSubmitProposal:
		return []string{typed.Proposer}
	case *govv1beta1.MsgDeposit:
		return []string{typed.Depositor}
	case *govv1beta1.MsgVote:
		return []string{typed.Voter}
	case *govv1beta1.MsgVoteWeighted:
		return []string{typed.Voter}
	default:
		return nil
	}
}

// configuredPlatformExecutors 汇总 ante 当前应视为平台执行器的地址。
// providers 必须从当前链 Params 提供地址；函数不加入任何源码后备值，
// 因此治理轮换后旧 Operator 会在下一次读取时立即失去受保护身份。
func configuredPlatformExecutors(ctx sdk.Context, providers ...platformExecutorAddressProvider) []string {
	var executors []string
	for _, provider := range providers {
		if provider == nil {
			continue
		}
		executors = append(executors, provider(ctx)...)
	}
	return executors
}

// configuredPlatformExecutorAddresses 从当前链上 Params 读取平台执行器地址。
// Params 缺失本身会让对应模块业务交易失败；ante 兜底不把这种链状态问题升级成全局拒绝，
// 读取失败时不会猜测部署身份，避免把已经轮换的历史地址永久保留为特权账户。
func (app *App) configuredPlatformExecutorAddresses(ctx sdk.Context) []string {
	var executors []string
	if params, err := app.RunKeeper.Params.Get(ctx); err == nil {
		executors = append(executors, params.DefaultRunOperator)
	}
	if params, err := app.ResourceKeeper.Params.Get(ctx); err == nil {
		executors = append(executors, params.DefaultResourceOperator)
	}
	return executors
}
