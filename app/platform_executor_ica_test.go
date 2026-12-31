package app

import (
	"bytes"
	"strings"
	"testing"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/baseapp"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	ibcicatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	ortokenomicstypes "orchain/x/ortokenomics/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

func TestPlatformExecutorICARouterEnforcesTokenomicsPolicyBeforeMsgServer(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	threshold, ok := math.NewIntFromString(params.PublicDelegationThresholdUor)
	require.True(t, ok)
	ownerBytes := bytes.Repeat([]byte{80}, 20)
	delegatorBytes := bytes.Repeat([]byte{81}, 20)
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	delegator, err := accountCodec.BytesToString(delegatorBytes)
	require.NoError(t, err)
	validator, err := validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Tokens: threshold, DelegatorShares: math.LegacyNewDecFromInt(threshold)},
		delegation:     stakingtypes.Delegation{Shares: math.LegacyNewDecFromInt(threshold.SubRaw(1))},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}, accountCodec: accountCodec}

	testCases := []struct {
		name    string
		message sdk.Msg
		error   string
	}{
		{
			name: "公众委托门槛",
			message: &stakingtypes.MsgDelegate{
				DelegatorAddress: delegator,
				ValidatorAddress: validator,
				Amount:           sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
			},
			error: "public delegation",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			inner := &platformExecutorICATestRouter{}
			router := newPlatformExecutorICAMessageRouterWithTokenomics(
				inner,
				appAnteTestCodec(),
				policy,
				appAnteTestExecutorProvider(t),
			)

			// ICA Host 直接路由 MsgServer，不会运行普通 Ante；共享策略必须在底层 Handler 写状态之前执行。
			_, err := router.Handler(testCase.message)(sdk.Context{}, testCase.message)
			require.ErrorContains(t, err, testCase.error)
			require.False(t, inner.handlerCalled)
		})
	}
}

// platformExecutorICATestRouter 记录被包装的真实消息路由是否收到执行请求。
// ICA Host 会先按消息类型取得 Handler，再直接调用该 Handler；测试替身必须精确模拟这两个阶段，
// 才能证明权限错误发生在底层 MsgServer 写状态之前，而不是仅在路由查询阶段返回了一个假阳性结果。
type platformExecutorICATestRouter struct {
	handlerCalled bool
}

var _ ibcicatypes.MessageRouter = (*platformExecutorICATestRouter)(nil)

// Handler 为任意已注册测试消息返回成功处理器，并在实际执行时记录调用。
func (router *platformExecutorICATestRouter) Handler(_ sdk.Msg) baseapp.MsgServiceHandler {
	return func(_ sdk.Context, _ sdk.Msg) (*sdk.Result, error) {
		router.handlerCalled = true
		return &sdk.Result{}, nil
	}
}

func TestPlatformExecutorICARouterRejectsTopLevelEthereumTransaction(t *testing.T) {
	inner := &platformExecutorICATestRouter{}
	router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
	forgedICAAddress := appAnteTestAddress(t, 70)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	message := appAnteTestSignedExecutorEthereumMsg(t, originsprecompile.RunAddress, calldata, forgedICAAddress)

	// ICA Host 只校验可写 protobuf From 等于 ICA 地址，不会从 Raw RLP 恢复真实 EVM signer，
	// 也不会重跑 Cosmos EVM Ante。即使 calldata 是允许的事实回写，所有 ICA EVM 消息也必须默认拒绝。
	handler := router.Handler(message)
	require.NotNil(t, handler)
	_, err = handler(sdk.Context{}, message)

	require.Error(t, err)
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "ICA EVM bypass should be unauthorized: %v", err)
	require.ErrorContains(t, err, "ICA")
	require.False(t, inner.handlerCalled)
}

func TestPlatformExecutorICARouterPreservesNormalNativeMessage(t *testing.T) {
	inner := &platformExecutorICATestRouter{}
	router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
	from := appAnteTestAddress(t, 71)
	message := &banktypes.MsgSend{
		FromAddress: from,
		ToAddress:   appAnteTestAddress(t, 72),
		Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
	}

	// 修复只封闭绕过执行器权限边界的路径；普通 ICA 账户发送原生 Bank 消息仍交给原路由，
	// 避免为了保护平台账号而无条件关闭整个 ICS-27 Host 的兼容能力。
	handler := router.Handler(message)
	require.NotNil(t, handler)
	_, err := handler(sdk.Context{}, message)

	require.NoError(t, err)
	require.True(t, inner.handlerCalled)
}

func TestPlatformExecutorICARouterEnforcesExecutorNativeWhitelist(t *testing.T) {
	t.Run("执行器不能通过 ICA 发送 Bank 消息", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
		message := &banktypes.MsgSend{
			FromAddress: appAnteTestRunOperator(t),
			ToAddress:   appAnteTestAddress(t, 73),
			Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
		}

		// ICA Host 没有外层交易 signer，必须从消息 protobuf signer 注解识别平台执行器，
		// 并复用“只允许 Run/Lease 事实回写”的默认拒绝白名单。
		_, err := router.Handler(message)(sdk.Context{}, message)

		require.Error(t, err)
		require.True(t, sdkerrors.ErrUnauthorized.Is(err), "executor bank message should be unauthorized: %v", err)
		require.False(t, inner.handlerCalled)
	})

	t.Run("执行器仍可直接回写 Run 事实", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
		message := &runtypes.MsgUpdateRunStatus{
			Operator: appAnteTestRunOperator(t),
			RunId:    1,
			Status:   runtypes.RunStatusRunning,
		}

		// 平台执行器的权限是“消息语义白名单”，不是“仅允许本地广播”；
		// 如果该地址确实是受控 ICA，直接原生事实回写仍符合执行器的权限范围。
		_, err := router.Handler(message)(sdk.Context{}, message)

		require.NoError(t, err)
		require.True(t, inner.handlerCalled)
	})

	t.Run("资源执行器可直接批准 created Lease 取消", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
		message := &resourcetypes.MsgCancelLease{
			Creator: appAnteTestResourceOperator(t),
			LeaseId: 1,
		}

		// ICA Host 只放行执行器本人直接签署的 Native 事实消息；
		// Keeper 仍会校验当前 Params，并把退款发给 Lease.lessee 而不是该执行器。
		_, err := router.Handler(message)(sdk.Context{}, message)

		require.NoError(t, err)
		require.True(t, inner.handlerCalled)
	})

	t.Run("合法大写执行器地址仍按同一身份回写", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
		message := &runtypes.MsgUpdateRunStatus{
			Operator: strings.ToUpper(appAnteTestRunOperator(t)),
			RunId:    1,
			Status:   runtypes.RunStatusRunning,
		}

		// protobuf signer 提取后得到规范小写地址，而消息原字段可以是合法整串大写 Bech32；
		// 白名单必须比较账户身份，不能把同一执行器的规范等价文本误判成越权。
		_, err := router.Handler(message)(sdk.Context{}, message)

		require.NoError(t, err)
		require.True(t, inner.handlerCalled)
	})
}

func TestPlatformExecutorICARouterRejectsNestedNativeExecutorForgery(t *testing.T) {
	inner := &platformExecutorICATestRouter{}
	router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
	grantee := appAnteTestAddress(t, 74)
	factMessage := &runtypes.MsgUpdateRunStatus{
		Operator: appAnteTestRunOperator(t),
		RunId:    1,
		Status:   runtypes.RunStatusRunning,
	}
	exec := &authz.MsgExec{
		Grantee: grantee,
		Msgs:    []*codectypes.Any{mustPackAnteTestMsg(t, factMessage)},
	}

	// 若链上遗留过执行器授予普通 grantee 的 authz，MsgExec 会通过全局 MessageRouter 直接执行嵌套事实消息；
	// ICA 包装器必须拒绝任何“非直接”的执行器 signer，不能把历史授权误当成本次执行器签名。
	_, err := router.Handler(exec)(sdk.Context{}, exec)

	require.Error(t, err)
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested executor forgery should be unauthorized: %v", err)
	require.False(t, inner.handlerCalled)
}

func TestPlatformExecutorICARouterRejectsNestedEthereumTransactions(t *testing.T) {
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	containerSigner := appAnteTestAddress(t, 75)
	nestedEVM := appAnteTestSignedExecutorEthereumMsg(t, originsprecompile.RunAddress, calldata, containerSigner)

	testCases := []struct {
		name string
		msg  sdk.Msg
	}{
		{
			name: "authz 容器",
			msg: &authz.MsgExec{
				Grantee: containerSigner,
				Msgs:    []*codectypes.Any{mustPackAnteTestMsg(t, nestedEVM)},
			},
		},
		{
			name: "gov 提案容器",
			msg: &govv1.MsgSubmitProposal{
				Proposer: containerSigner,
				Messages: []*codectypes.Any{mustPackAnteTestMsg(t, nestedEVM)},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			inner := &platformExecutorICATestRouter{}
			router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))

			// 容器的外层 signer 可以合法等于 ICA 地址，但容器 Keeper 会用全局路由执行内层消息；
			// 因此包装器必须在首次 ICA packet 执行时递归解包，不能只检查根消息类型。
			_, err := router.Handler(testCase.msg)(sdk.Context{}, testCase.msg)

			require.Error(t, err)
			require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested ICA EVM message should be unauthorized: %v", err)
			require.ErrorContains(t, err, "EVM")
			require.False(t, inner.handlerCalled)
		})
	}
}

func TestPlatformExecutorICARouterReadsCurrentExecutorsAtExecutionTime(t *testing.T) {
	inner := &platformExecutorICATestRouter{}
	currentExecutor := ""
	provider := func(_ sdk.Context) []string { return []string{currentExecutor} }
	router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), provider)
	message := &banktypes.MsgSend{
		FromAddress: appAnteTestAddress(t, 76),
		ToAddress:   appAnteTestAddress(t, 77),
		Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
	}
	handler := router.Handler(message)
	require.NotNil(t, handler)

	// 先取得 Handler、再模拟治理把发送者设置为当前执行器；若地址在构造期被缓存，
	// 这个 Bank 消息会被错误放行。执行时调用 provider 才能覆盖参数更新与 packet 到达之间的竞态窗口。
	currentExecutor = message.FromAddress
	_, err := handler(sdk.Context{}, message)

	require.Error(t, err)
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "new current executor should be protected immediately: %v", err)
	require.False(t, inner.handlerCalled)
}

func TestPlatformExecutorICARouterFailsClosedOnInvalidRoutingContext(t *testing.T) {
	t.Run("执行消息类型与路由类型不一致", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, appAnteTestCodec(), appAnteTestExecutorProvider(t))
		routeMessage := &banktypes.MsgSend{
			FromAddress: appAnteTestAddress(t, 78),
			ToAddress:   appAnteTestAddress(t, 79),
			Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
		}
		executionMessage := &runtypes.MsgUpdateRunStatus{
			Operator: appAnteTestRunOperator(t),
			RunId:    1,
			Status:   runtypes.RunStatusRunning,
		}

		// 底层 handler 是按 routeMessage 选择的，调用者不能在取得闭包后替换为另一种请求类型。
		_, err := router.Handler(routeMessage)(sdk.Context{}, executionMessage)

		require.Error(t, err)
		require.True(t, sdkerrors.ErrInvalidRequest.Is(err), "route mismatch should be invalid request: %v", err)
		require.False(t, inner.handlerCalled)
	})

	t.Run("缺失 signer codec", func(t *testing.T) {
		inner := &platformExecutorICATestRouter{}
		router := newPlatformExecutorICAMessageRouter(inner, nil)
		message := &banktypes.MsgSend{
			FromAddress: appAnteTestAddress(t, 80),
			ToAddress:   appAnteTestAddress(t, 81),
			Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
		}

		// 没有生产 Codec 就无法通用提取 Bank/Staking/未来模块 signer，必须拒绝而不是退回易漏项的手工类型清单。
		_, err := router.Handler(message)(sdk.Context{}, message)

		require.Error(t, err)
		require.True(t, sdkerrors.ErrInvalidRequest.Is(err), "nil codec should fail closed: %v", err)
		require.False(t, inner.handlerCalled)
	})
}
