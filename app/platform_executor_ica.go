package app

import (
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"

	"orchain/internal/platform"
)

// platformExecutorICAMessageRouter 只装饰 ICS-27 Host 使用的消息路由。
// ICA Host 会在完成 protobuf signer 字段校验后直接调用 MsgServiceRouter，不会执行 BaseApp/Cosmos EVM Ante；
// 因此这里必须在任何 MsgServer 写状态之前补回 Origins 的执行器职责边界，同时不影响 Transfer、ICA Controller 和普通交易路由。
type platformExecutorICAMessageRouter struct {
	inner            icatypes.MessageRouter
	codec            codec.Codec
	providers        []platformExecutorAddressProvider
	tokenomicsPolicy *tokenomicsStakingPolicy
}

var _ icatypes.MessageRouter = (*platformExecutorICAMessageRouter)(nil)

// newPlatformExecutorICAMessageRouter 创建 ICA Host 专用的运行时权限装饰器。
// providers 保留为函数而不是预先展开的地址切片，确保治理更新 Run/Resource Params 后，
// 已经取得的 Handler 闭包在真正执行 packet 时仍读取当前区块状态，不会继续信任旧执行器。
func newPlatformExecutorICAMessageRouter(
	inner icatypes.MessageRouter,
	cdc codec.Codec,
	providers ...platformExecutorAddressProvider,
) icatypes.MessageRouter {
	return &platformExecutorICAMessageRouter{inner: inner, codec: cdc, providers: providers}
}

// newPlatformExecutorICAMessageRouterWithTokenomics 在生产 ICA Host 路由上同时安装质押经济规则。
// 保留上面的基础构造器只用于现有平台执行器单元测试；生产装配必须调用本函数，避免 ICA 绕过 Ante。
func newPlatformExecutorICAMessageRouterWithTokenomics(
	inner icatypes.MessageRouter,
	cdc codec.Codec,
	policy tokenomicsStakingPolicy,
	providers ...platformExecutorAddressProvider,
) icatypes.MessageRouter {
	router := &platformExecutorICAMessageRouter{
		inner:            inner,
		codec:            cdc,
		providers:        providers,
		tokenomicsPolicy: &policy,
	}
	return router
}

// Handler 先保留底层路由的“未注册消息返回 nil”语义，再包装真正的消息执行阶段。
func (router *platformExecutorICAMessageRouter) Handler(routeMessage sdk.Msg) baseapp.MsgServiceHandler {
	if router == nil || router.inner == nil || isNilSDKMessage(routeMessage) {
		// 真实 ICA 解码不会产生 nil 消息；异常装配必须返回确定性错误处理器，不能 panic 终止节点进程。
		return platformExecutorICAErrorHandler(sdkerrors.ErrInvalidRequest.Wrap("ICA host message router is not configured or route message is nil"))
	}
	innerHandler := router.inner.Handler(routeMessage)
	if innerHandler == nil {
		// IBC-Go 依赖 nil 区分未注册路由并返回 ErrInvalidRoute，因此此分支必须保持官方接口语义。
		return nil
	}

	return func(ctx sdk.Context, request sdk.Msg) (*sdk.Result, error) {
		if isNilSDKMessage(request) {
			return nil, sdkerrors.ErrInvalidRequest.Wrap("ICA host execution message is nil")
		}
		if sdk.MsgTypeURL(routeMessage) != sdk.MsgTypeURL(request) {
			// Handler 是按 routeMessage 的 TypeURL 选出的；执行时换成另一类型可能调用错误 MsgServer，必须在权限遍历前拒绝。
			return nil, sdkerrors.ErrInvalidRequest.Wrapf(
				"ICA host route message %s does not match execution message %s",
				sdk.MsgTypeURL(routeMessage),
				sdk.MsgTypeURL(request),
			)
		}
		if router.codec == nil {
			return nil, sdkerrors.ErrInvalidRequest.Wrap("ICA host platform executor signer codec is not configured")
		}

		configuredExecutors := configuredPlatformExecutors(ctx, router.providers...)
		traversal := &platformExecutorMessageTraversal{}
		if err := rejectPlatformExecutorICAMessage(request, configuredExecutors, router.codec, 1, traversal); err != nil {
			return nil, err
		}
		if router.tokenomicsPolicy != nil {
			// ICA 的每条消息在此处校验后立即执行，因此后一条消息会读取前一条已经写入的状态；
			// 与普通 Ante 的整笔预校验不同，这里不需要额外模拟同一 packet 的 Shares 变化。
			tokenomicsTraversal := &platformExecutorMessageTraversal{}
			if err := validateTokenomicsStakingMessage(ctx, request, *router.tokenomicsPolicy, 1, tokenomicsTraversal); err != nil {
				return nil, err
			}
		}
		return innerHandler(ctx, request)
	}
}

// platformExecutorICAErrorHandler 把构造期异常转成与正常 Handler 相同的确定性错误结果。
func platformExecutorICAErrorHandler(err error) baseapp.MsgServiceHandler {
	return func(_ sdk.Context, _ sdk.Msg) (*sdk.Result, error) {
		return nil, err
	}
}

// rejectPlatformExecutorICAMessage 递归检查一条由 ICA Host 直接路由的消息。
// ICA 路径没有 EVM 签名恢复、gas、nonce、扩展选项和 fee Ante，所以任何深度的 MsgEthereumTx 都不能安全执行；
// 原生平台执行器消息仅允许根级事实回写，authz/gov 等容器中的 signer 不代表本次真实执行器签名。
func rejectPlatformExecutorICAMessage(
	msg sdk.Msg,
	configuredExecutors []string,
	cdc codec.Codec,
	level int,
	traversal *platformExecutorMessageTraversal,
) error {
	if traversal == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("ICA host platform executor traversal is not configured")
	}
	if err := traversal.enter(level); err != nil {
		return err
	}
	if isNilSDKMessage(msg) {
		return sdkerrors.ErrInvalidRequest.Wrap("ICA host message is nil")
	}
	if _, ok := msg.(*evmtypes.MsgEthereumTx); ok {
		// 即便目标是 0902/0903 且 selector 属于事实回写，Raw signer 也可能与可写 From 不一致；
		// ICA Host 无法复用 Cosmos EVM 的完整 Ante，因此 EVM 消息整体默认拒绝。
		return sdkerrors.ErrUnauthorized.Wrapf("ICA host cannot execute EVM message %s outside Cosmos EVM Ante", sdk.MsgTypeURL(msg))
	}
	if cdc == nil {
		return sdkerrors.ErrInvalidRequest.Wrap("ICA host platform executor signer codec is not configured")
	}

	for _, actor := range activeUserMsgActors(msg) {
		if platform.IsConfiguredExecutorAddress(actor, configuredExecutors...) {
			return sdkerrors.ErrUnauthorized.Wrapf(
				"platform executor %s cannot be an active actor in ICA host message %s",
				actor,
				sdk.MsgTypeURL(msg),
			)
		}
	}

	signers, _, err := cdc.GetMsgV1Signers(msg)
	if err != nil {
		return sdkerrors.ErrInvalidRequest.Wrapf("extract ICA host message signers for %s: %v", sdk.MsgTypeURL(msg), err)
	}
	for _, signerBytes := range signers {
		signer, err := sdk.Bech32ifyAddressBytes("origins", signerBytes)
		if err != nil {
			return sdkerrors.ErrInvalidAddress.Wrapf("encode ICA host message signer: %v", err)
		}
		if !platform.IsConfiguredExecutorAddress(signer, configuredExecutors...) {
			continue
		}
		if level == 1 && isAllowedPlatformExecutorNativeFactMessage(msg, signer) {
			continue
		}
		return sdkerrors.ErrUnauthorized.Wrapf(
			"platform executor %s may only execute a direct native Run/Lease fact writeback through ICA host, got %s at level %d",
			signer,
			sdk.MsgTypeURL(msg),
			level,
		)
	}

	switch container := msg.(type) {
	case *authz.MsgExec:
		if err := traversal.reserveChildren(len(container.Msgs)); err != nil {
			return err
		}
		nestedMessages, err := container.GetMessages()
		if err != nil {
			return sdkerrors.ErrInvalidRequest.Wrapf("unpack ICA host authz messages: %v", err)
		}
		return rejectPlatformExecutorICANestedMessages(nestedMessages, configuredExecutors, cdc, level, traversal)
	case *govv1.MsgSubmitProposal:
		if err := traversal.reserveChildren(len(container.Messages)); err != nil {
			return err
		}
		nestedMessages, err := container.GetMsgs()
		if err != nil {
			return sdkerrors.ErrInvalidRequest.Wrapf("unpack ICA host governance proposal messages: %v", err)
		}
		return rejectPlatformExecutorICANestedMessages(nestedMessages, configuredExecutors, cdc, level, traversal)
	default:
		return nil
	}
}

// rejectPlatformExecutorICANestedMessages 使用同一个深度和总节点预算遍历容器子消息。
func rejectPlatformExecutorICANestedMessages(
	messages []sdk.Msg,
	configuredExecutors []string,
	cdc codec.Codec,
	parentLevel int,
	traversal *platformExecutorMessageTraversal,
) error {
	for _, nestedMessage := range messages {
		if err := rejectPlatformExecutorICAMessage(nestedMessage, configuredExecutors, cdc, parentLevel+1, traversal); err != nil {
			return err
		}
	}
	return nil
}
