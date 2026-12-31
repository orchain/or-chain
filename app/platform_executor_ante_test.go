package app

import (
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	codectestutil "github.com/cosmos/cosmos-sdk/codec/testutil"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/std"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	sdkmodule "github.com/cosmos/cosmos-sdk/types/module"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	bankmodule "github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	anteinterfaces "github.com/cosmos/evm/ante/interfaces"
	evmmodule "github.com/cosmos/evm/x/vm"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
	protov2 "google.golang.org/protobuf/proto"

	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
	registrymodule "orchain/x/registry/module"
	registrytypes "orchain/x/registry/types"
	resourcemodule "orchain/x/resource/module"
	resourcetypes "orchain/x/resource/types"
	runmodule "orchain/x/run/module"
	runtypes "orchain/x/run/types"
)

type platformExecutorTestTx struct {
	msgs      []sdk.Msg
	signers   [][]byte
	signerErr error
}

// platformExecutorFeegrantTestTx 在最小测试交易上补齐 sdk.FeeTx，模拟真实交易的 fee payer/granter 元数据。
// FeeGranter 不属于 GetSigners，必须单独建模，才能复现普通 grantee 消耗平台执行器历史 feegrant 的路径。
type platformExecutorFeegrantTestTx struct {
	platformExecutorTestTx
	fee        sdk.Coins
	gas        uint64
	feePayer   []byte
	feeGranter []byte
}

func (tx platformExecutorTestTx) GetMsgs() []sdk.Msg {
	return tx.msgs
}

func (tx platformExecutorTestTx) GetMsgsV2() ([]protov2.Message, error) {
	return nil, nil
}

// GetSigners 模拟 Cosmos SDK 真实 Tx 暴露的签名账户列表，供 Ante 在消息类型之外执行平台账号默认拒绝策略。
func (tx platformExecutorTestTx) GetSigners() ([][]byte, error) {
	return tx.signers, tx.signerErr
}

func (tx platformExecutorFeegrantTestTx) GetGas() uint64 {
	return tx.gas
}

func (tx platformExecutorFeegrantTestTx) GetFee() sdk.Coins {
	return tx.fee
}

func (tx platformExecutorFeegrantTestTx) FeePayer() []byte {
	return tx.feePayer
}

func (tx platformExecutorFeegrantTestTx) FeeGranter() []byte {
	return tx.feeGranter
}

func TestPlatformExecutorAnteRejectsDirectActiveMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  sdk.Msg
	}{
		{
			name: "governance vote",
			msg: &govv1.MsgVote{
				Voter:      appAnteTestRunOperator(t),
				ProposalId: 1,
				Option:     govv1.OptionYes,
			},
		},
		{
			name: "registry register agent",
			msg: &registrytypes.MsgRegisterAgent{
				Creator:   appAnteTestResourceOperator(t),
				Name:      "Executor Agent",
				AgentType: "text",
				PriceUor:  sdk.NewInt64Coin(amount.BaseDenom, 1),
			},
		},
		{
			name: "resource create lease",
			msg: &resourcetypes.MsgCreateLease{
				Creator:       appAnteTestRunOperator(t),
				Lessee:        appAnteTestRunOperator(t),
				ResourceId:    1,
				BillingPeriod: resourcetypes.BillingPeriodMonth,
				PeriodCount:   1,
			},
		},
		{
			name: "run create agent run",
			msg: &runtypes.MsgCreateAgentRun{
				Creator:   appAnteTestResourceOperator(t),
				AgentId:   1,
				InputHash: "hash",
				InputUri:  "ipfs://input",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calledNext := false
			handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			})

			_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{tc.msg}}, false)

			require.ErrorContains(t, err, "platform executor")
			require.True(t, sdkerrors.ErrUnauthorized.Is(err), "platform executor active message should be unauthorized: %v", err)
			require.False(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteRejectsAuthzExecByPlatformGrantee(t *testing.T) {
	normalCreator := appAnteTestAddress(t, 1)
	msgExec := authz.MsgExec{
		Grantee: appAnteTestRunOperator(t),
		Msgs: []*codectypes.Any{
			mustPackAnteTestMsg(t, &registrytypes.MsgRegisterWorkflow{
				Creator:   normalCreator,
				Name:      "Normal Workflow",
				PriceUor:  sdk.NewInt64Coin(amount.BaseDenom, 1),
				StepCount: 1,
			}),
		},
	}
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{&msgExec}}, false)

	require.ErrorContains(t, err, "authz")
	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "platform executor authz exec should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteRejectsConfiguredExecutorAddress(t *testing.T) {
	configuredExecutor := appAnteTestAddress(t, 9)
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t,
		func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		},
		func(ctx sdk.Context) []string {
			// 该地址模拟参数变更后生效的执行器账号。
			return []string{configuredExecutor}
		},
	)

	_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{
		&govv1.MsgVote{
			Voter:      configuredExecutor,
			ProposalId: 1,
			Option:     govv1.OptionYes,
		},
	}}, false)

	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "configured executor should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteRejectsNestedPlatformActor(t *testing.T) {
	normalGrantee := appAnteTestAddress(t, 2)
	msgExec := authz.MsgExec{
		Grantee: normalGrantee,
		Msgs: []*codectypes.Any{
			mustPackAnteTestMsg(t, &govv1.MsgVote{
				Voter:      appAnteTestResourceOperator(t),
				ProposalId: 1,
				Option:     govv1.OptionNo,
			}),
		},
	}
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{&msgExec}}, false)

	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested platform actor should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteRejectsGovernanceProposalNestedPlatformActor(t *testing.T) {
	normalProposer := appAnteTestAddress(t, 22)
	proposal := &govv1.MsgSubmitProposal{
		Proposer: normalProposer,
		Messages: []*codectypes.Any{
			mustPackAnteTestMsg(t, &govv1.MsgVote{
				Voter:      appAnteTestResourceOperator(t),
				ProposalId: 1,
				Option:     govv1.OptionYes,
			}),
		},
	}
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// 外层提案人是普通用户也不能把嵌套消息的 voter/creator 伪装成平台执行器；
	// gov 通过 MessageRouter 执行时不会重新验证嵌套消息签名，必须在原交易 Ante 中递归拒绝。
	_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{proposal}}, false)

	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested governance platform actor should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteRejectsGovernanceProposalForgingOperatorLeaseCancel(t *testing.T) {
	normalProposer := appAnteTestAddress(t, 23)
	proposal := &govv1.MsgSubmitProposal{
		Proposer: normalProposer,
		Messages: []*codectypes.Any{
			mustPackAnteTestMsg(t, &resourcetypes.MsgCancelLease{
				Creator: appAnteTestResourceOperator(t),
				LeaseId: 1,
			}),
		},
	}
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// gov 执行通过的提案时不会重新校验嵌套 MsgCancelLease 的 Operator 签名；
	// 普通提案人不能仅靠伪造 creator 字段触发租户退款和资源容量释放。
	_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{proposal}}, false)

	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested operator lease cancel should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteRejectsNestedEVMTransactions(t *testing.T) {
	normalProposer := appAnteTestAddress(t, 40)
	forgedFrom := appAnteTestAddress(t, 41)
	govModuleAddress, err := sdk.Bech32ifyAddressBytes("origins", authtypes.NewModuleAddress(govtypes.ModuleName))
	require.NoError(t, err)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)

	// Raw RLP 由受保护的默认 Run 执行器真实签名，但 From 被伪造成普通地址。
	// 顶层 Cosmos EVM Ante 能从 Raw 恢复真实 signer；gov/authz 的 MessageRouter 嵌套执行不会再次运行该 Ante，
	// 因此不能信任嵌套 MsgEthereumTx 的可写 From 字段，必须把全部嵌套 EVM 交易统一拒绝。
	legacyMessage := appAnteTestSignedExecutorEthereumMsg(t, originsprecompile.RunAddress, calldata, forgedFrom)
	setCodeMessage := appAnteTestSetCodeEthereumMsg(t, originsprecompile.RunAddress, calldata)
	// 治理提案执行时嵌套 signer 必须是 gov module；伪造为真实 authority 才能覆盖可执行的绕过形态。
	setCodeMessage.From = appAnteTestAddressBytes(t, govModuleAddress)

	testCases := []struct {
		name     string
		msg      sdk.Msg
		useCodec bool
	}{
		{
			name: "governance proposal nested legacy EVM",
			msg: &govv1.MsgSubmitProposal{
				// 治理容器内的 EVM 消息不能绕过原交易 Ante，拒绝判断必须发生在嵌套执行前。
				Proposer: normalProposer,
				Messages: []*codectypes.Any{mustPackAnteTestMsg(t, legacyMessage)},
			},
		},
		{
			name: "governance proposal nested EIP-7702 EVM",
			msg: &govv1.MsgSubmitProposal{
				Proposer: normalProposer,
				Messages: []*codectypes.Any{mustPackAnteTestMsg(t, setCodeMessage)},
			},
		},
		{
			name: "authz exec nested legacy EVM",
			msg: &authz.MsgExec{
				Grantee: normalProposer,
				Msgs:    []*codectypes.Any{mustPackAnteTestMsg(t, legacyMessage)},
			},
			useCodec: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			calledNext := false
			next := func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			}
			handler := newPlatformExecutorAnteHandlerForTest(t, next)
			if testCase.useCodec {
				handler = newPlatformExecutorAnteHandlerWithCodecForTest(t, next, appAnteTestCodec())
			}

			_, err := handler(sdk.Context{}, platformExecutorTestTx{
				msgs:    []sdk.Msg{testCase.msg},
				signers: [][]byte{appAnteTestAddressBytes(t, normalProposer)},
			}, false)

			require.ErrorContains(t, err, "nested EVM")
			require.True(t, sdkerrors.ErrUnauthorized.Is(err), "nested EVM transaction should be unauthorized: %v", err)
			require.False(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteBoundsNestedMessageTraversal(t *testing.T) {
	normalAddress := appAnteTestAddress(t, 42)
	normalBytes := appAnteTestAddressBytes(t, normalAddress)
	normalRecipient := appAnteTestAddress(t, 43)
	leaf := sdk.Msg(&banktypes.MsgSend{
		FromAddress: normalAddress,
		ToAddress:   normalRecipient,
		Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
	})

	wrapAuthz := func(inner sdk.Msg, count int) sdk.Msg {
		for index := 0; index < count; index++ {
			inner = &authz.MsgExec{
				Grantee: normalAddress,
				Msgs:    []*codectypes.Any{mustPackAnteTestMsg(t, inner)},
			}
		}
		return inner
	}

	t.Run("与 Cosmos EVM 一致允许五层 authz 包装", func(t *testing.T) {
		calledNext := false
		handler := newPlatformExecutorAnteHandlerWithCodecForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		}, appAnteTestCodec())

		// 根消息 level=1，五层 MsgExec 后的 Bank 叶子位于 level=6；
		// 这与 Cosmos EVM 官方 maxNestedMsgs=7 的单分支允许边界一致，避免安全层误拒合法 authz。
		_, err := handler(sdk.Context{}, platformExecutorTestTx{
			msgs:    []sdk.Msg{wrapAuthz(leaf, 5)},
			signers: [][]byte{normalBytes},
		}, false)

		require.NoError(t, err)
		require.True(t, calledNext)
	})

	t.Run("拒绝第七层消息", func(t *testing.T) {
		calledNext := false
		handler := newPlatformExecutorAnteHandlerWithCodecForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		}, appAnteTestCodec())

		_, err := handler(sdk.Context{}, platformExecutorTestTx{
			msgs:    []sdk.Msg{wrapAuthz(leaf, 6)},
			signers: [][]byte{normalBytes},
		}, false)

		require.ErrorContains(t, err, "nesting depth")
		require.True(t, sdkerrors.ErrInvalidRequest.Is(err), "over-depth nested messages should be invalid request: %v", err)
		require.False(t, calledNext)
	})

	t.Run("拒绝超过共享节点预算的宽提案", func(t *testing.T) {
		const overBudgetNestedMessages = 1024
		messages := make([]*codectypes.Any, overBudgetNestedMessages)
		packedLeaf := mustPackAnteTestMsg(t, leaf)
		for index := range messages {
			messages[index] = packedLeaf
		}
		proposal := &govv1.MsgSubmitProposal{
			Proposer: normalAddress,
			Messages: messages,
		}
		calledNext := false
		handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		})

		// 根 gov 消息也计入共享预算，因此再携带 max 个叶子时必然超过上限；
		// 这把攻击者可触发的 Any 解包和 signer 检查固定为 O(max)，不依赖后置 Ante 的 gas 计量。
		_, err := handler(sdk.Context{}, platformExecutorTestTx{
			msgs:    []sdk.Msg{proposal},
			signers: [][]byte{normalBytes},
		}, false)

		require.ErrorContains(t, err, "message traversal budget")
		require.True(t, sdkerrors.ErrInvalidRequest.Is(err), "over-budget nested messages should be invalid request: %v", err)
		require.False(t, calledNext)
	})
}

func TestPlatformExecutorAnteDefaultDeniesUnlistedSignedMessages(t *testing.T) {
	executor := appAnteTestRunOperator(t)
	executorBytes := appAnteTestAddressBytes(t, executor)
	// 创建 Run 是用户主动授权动作，合法三参数 calldata 也不能由平台执行器签署。
	createRunCalldata, err := originsprecompile.RunABI.Pack("createAgentRun", uint64(1), [32]byte{1}, "ipfs://input")
	require.NoError(t, err)
	proxyCalldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	proxyAddress := common.HexToAddress("0x1111111111111111111111111111111111111111")

	for _, testCase := range []struct {
		name string
		msg  sdk.Msg
	}{
		{
			name: "nil message",
			msg:  nil,
		},
		{
			name: "bank send",
			msg: &banktypes.MsgSend{
				FromAddress: executor,
				ToAddress:   appAnteTestAddress(t, 31),
				Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
			},
		},
		{
			name: "native create Run authorization",
			msg: &runtypes.MsgCreateRunAuthorization{
				Owner: executor, SpendLimitUor: sdk.NewInt64Coin(amount.BaseDenom, 10), ExpiresAt: 1_000,
			},
		},
		{
			name: "native update Run authorization",
			msg: &runtypes.MsgUpdateRunAuthorization{
				Owner: executor, AuthorizationId: 1,
				SpendLimitUor: sdk.NewInt64Coin(amount.BaseDenom, 20), ExpiresAt: 2_000,
			},
		},
		{
			name: "native revoke Run authorization",
			msg:  &runtypes.MsgRevokeRunAuthorization{Owner: executor, AuthorizationId: 1},
		},
		{
			name: "EVM active Run method",
			msg:  appAnteTestEthereumMsg(originsprecompile.RunAddress, createRunCalldata),
		},
		{
			name: "EVM proxy around allowed selector",
			msg:  appAnteTestEthereumMsg(proxyAddress, proxyCalldata),
		},
		{
			name: "EVM EIP-7702 authorization around allowed selector",
			msg:  appAnteTestSetCodeEthereumMsg(t, originsprecompile.RunAddress, proxyCalldata),
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			calledNext := false
			handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			})

			_, err := handler(sdk.Context{}, platformExecutorTestTx{msgs: []sdk.Msg{testCase.msg}, signers: [][]byte{executorBytes}}, false)

			require.ErrorContains(t, err, "platform executor")
			require.True(t, sdkerrors.ErrUnauthorized.Is(err), "unlisted executor message should be unauthorized: %v", err)
			require.False(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteRejectsSponsoredExecutorSetCodeAuthorization(t *testing.T) {
	normalSponsor := appAnteTestAddress(t, 38)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// EIP-7702 允许普通 sponsor 提交由另一个 EOA 签名的 authorization；
	// 外层 signer 不是执行器时也必须扫描授权 authority，否则可先给执行器 EOA 安装恶意委托代码，再由普通账户触发越权调用。
	_, err = handler(sdk.Context{}, platformExecutorTestTx{
		msgs:    []sdk.Msg{appAnteTestSetCodeEthereumMsg(t, originsprecompile.RunAddress, calldata)},
		signers: [][]byte{appAnteTestAddressBytes(t, normalSponsor)},
	}, false)

	require.ErrorContains(t, err, "EIP-7702")
	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "sponsored executor authorization should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteAllowsSponsoredExecutorSetCodeClearAuthorization(t *testing.T) {
	normalSponsor := appAnteTestAddress(t, 44)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// EIP-7702 的零 delegation 地址用于清除 EOA 已安装的委托代码。
	// 若升级前平台执行器已被授权，必须允许普通 sponsor 提交执行器签名的清除 tuple，不能让保护层把历史风险永久锁死。
	_, err = handler(sdk.Context{}, platformExecutorTestTx{
		msgs:    []sdk.Msg{appAnteTestSetCodeClearEthereumMsg(t, originsprecompile.RunAddress, calldata)},
		signers: [][]byte{appAnteTestAddressBytes(t, normalSponsor)},
	}, false)

	require.NoError(t, err)
	require.True(t, calledNext)
}

func TestPlatformExecutorAntePreservesInvalidNormalSetCodeAuthorizationSemantics(t *testing.T) {
	normalSponsor := appAnteTestAddress(t, 39)
	calldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// Cosmos EVM 会逐项忽略无法恢复 authority 的无效 EIP-7702 tuple；
	// Origins 保护层只需阻断可恢复且命中执行器的授权，不能改变普通用户无效 tuple 的上游处理语义。
	_, err = handler(sdk.Context{}, platformExecutorTestTx{
		msgs:    []sdk.Msg{appAnteTestInvalidSetCodeEthereumMsg(originsprecompile.RunAddress, calldata)},
		signers: [][]byte{appAnteTestAddressBytes(t, normalSponsor)},
	}, false)

	require.NoError(t, err)
	require.True(t, calledNext)
}

func TestPlatformExecutorAnteRejectsProtectedGranterThroughAuthz(t *testing.T) {
	executor := appAnteTestRunOperator(t)
	normalGrantee := appAnteTestAddress(t, 33)
	normalRecipient := appAnteTestAddress(t, 34)
	testCodec := appAnteTestCodec()

	for _, testCase := range []struct {
		name   string
		nested sdk.Msg
	}{
		{
			name: "Bank 权限",
			nested: &banktypes.MsgSend{
				FromAddress: executor,
				ToAddress:   normalRecipient,
				Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
			},
		},
		{
			name: "事实回写权限",
			nested: &runtypes.MsgUpdateRunStatus{
				Operator: executor,
				RunId:    1,
				Status:   runtypes.RunStatusRunning,
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			msgExec := &authz.MsgExec{
				Grantee: normalGrantee,
				Msgs:    []*codectypes.Any{mustPackAnteTestMsg(t, testCase.nested)},
			}
			calledNext := false
			handler := newPlatformExecutorAnteHandlerWithCodecForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			}, testCodec)

			// authz 外层交易只把普通 grantee 暴露为 signer；真正的 granter 在嵌套消息 signer 字段中。
			// 平台执行器的任何历史授权都不能让普通账户代它转账或回写事实，否则会绕过“必须由 operator 本人签名”的默认拒绝边界。
			_, err := handler(sdk.Context{}, platformExecutorTestTx{
				msgs:    []sdk.Msg{msgExec},
				signers: [][]byte{appAnteTestAddressBytes(t, normalGrantee)},
			}, false)

			require.ErrorContains(t, err, "authz")
			require.ErrorContains(t, err, "platform executor")
			require.True(t, sdkerrors.ErrUnauthorized.Is(err), "protected authz granter should be unauthorized: %v", err)
			require.False(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteAllowsNormalGranterThroughAuthz(t *testing.T) {
	normalGranter := appAnteTestAddress(t, 35)
	normalGrantee := appAnteTestAddress(t, 36)
	msgExec := &authz.MsgExec{
		Grantee: normalGrantee,
		Msgs: []*codectypes.Any{mustPackAnteTestMsg(t, &banktypes.MsgSend{
			FromAddress: normalGranter,
			ToAddress:   appAnteTestAddress(t, 37),
			Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
		})},
	}
	calledNext := false
	handler := newPlatformExecutorAnteHandlerWithCodecForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	}, appAnteTestCodec())

	// 保护范围只针对固定或治理配置的平台执行器；普通用户之间的 SDK authz 语义必须保持不变。
	_, err := handler(sdk.Context{}, platformExecutorTestTx{
		msgs:    []sdk.Msg{msgExec},
		signers: [][]byte{appAnteTestAddressBytes(t, normalGrantee)},
	}, false)

	require.NoError(t, err)
	require.True(t, calledNext)
}

func TestPlatformExecutorAnteProtectsFeegrantFunds(t *testing.T) {
	executor := appAnteTestRunOperator(t)
	executorBytes := appAnteTestAddressBytes(t, executor)
	normalPayer := appAnteTestAddress(t, 45)
	normalPayerBytes := appAnteTestAddressBytes(t, normalPayer)
	normalGranter := appAnteTestAddress(t, 46)
	normalGranterBytes := appAnteTestAddressBytes(t, normalGranter)
	fee := sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1))
	normalMessage := &banktypes.MsgSend{
		FromAddress: normalPayer,
		ToAddress:   appAnteTestAddress(t, 47),
		Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
	}

	t.Run("拒绝消耗平台执行器的历史 feegrant", func(t *testing.T) {
		calledNext := false
		handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		})

		// GetSigners 只包含普通 fee payer，FeeGranter 由 SDK 单独读取；
		// 没有专门检查时，普通账户可以反复用旧 allowance 消耗执行器为链下回写预留的 gas 余额。
		_, err := handler(sdk.Context{}, platformExecutorFeegrantTestTx{
			platformExecutorTestTx: platformExecutorTestTx{msgs: []sdk.Msg{normalMessage}, signers: [][]byte{normalPayerBytes}},
			fee:                    fee,
			gas:                    200_000,
			feePayer:               normalPayerBytes,
			feeGranter:             executorBytes,
		}, false)

		require.ErrorContains(t, err, "feegrant")
		require.ErrorContains(t, err, "platform executor")
		require.True(t, sdkerrors.ErrUnauthorized.Is(err), "protected fee granter should be unauthorized: %v", err)
		require.False(t, calledNext)
	})

	t.Run("保留普通用户 feegrant", func(t *testing.T) {
		calledNext := false
		handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		})

		_, err := handler(sdk.Context{}, platformExecutorFeegrantTestTx{
			platformExecutorTestTx: platformExecutorTestTx{msgs: []sdk.Msg{normalMessage}, signers: [][]byte{normalPayerBytes}},
			fee:                    fee,
			gas:                    200_000,
			feePayer:               normalPayerBytes,
			feeGranter:             normalGranterBytes,
		}, false)

		require.NoError(t, err)
		require.True(t, calledNext)
	})

	t.Run("执行器本人付费的事实回写仍可通过", func(t *testing.T) {
		calledNext := false
		handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
			calledNext = true
			return ctx, nil
		})
		factMessage := &runtypes.MsgUpdateRunStatus{
			Operator: executor,
			RunId:    1,
			Status:   runtypes.RunStatusRunning,
		}

		// FeeGranter 与 FeePayer 相同时 SDK 不消耗 allowance，只从本人账户扣费；
		// 此时继续交给 signer 白名单判断，不能误伤执行器合法事实回写。
		_, err := handler(sdk.Context{}, platformExecutorFeegrantTestTx{
			platformExecutorTestTx: platformExecutorTestTx{msgs: []sdk.Msg{factMessage}, signers: [][]byte{executorBytes}},
			fee:                    fee,
			gas:                    200_000,
			feePayer:               executorBytes,
			feeGranter:             executorBytes,
		}, false)

		require.NoError(t, err)
		require.True(t, calledNext)
	})
}

func TestPlatformExecutorAnteRejectsMalformedFeeMetadataWithoutPanic(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig(bankmodule.AppModuleBasic{})
	normalFromBytes := appAnteTestAddressBytes(t, appAnteTestAddress(t, 48))
	normalToBytes := appAnteTestAddressBytes(t, appAnteTestAddress(t, 49))
	cosmosFrom, err := sdk.Bech32ifyAddressBytes("cosmos", normalFromBytes)
	require.NoError(t, err)
	cosmosTo, err := sdk.Bech32ifyAddressBytes("cosmos", normalToBytes)
	require.NoError(t, err)

	buildTx := func(withMessage bool) sdk.Tx {
		builder := encodingConfig.TxConfig.NewTxBuilder()
		if withMessage {
			require.NoError(t, builder.SetMsgs(&banktypes.MsgSend{
				FromAddress: cosmosFrom,
				ToAddress:   cosmosTo,
				Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
			}))
		}
		builder.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)))
		builder.SetGasLimit(200_000)
		return builder.GetTx()
	}

	for _, testCase := range []struct {
		name        string
		withMessage bool
		granter     string
	}{
		{
			name:        "非法 fee granter Bech32",
			withMessage: true,
			granter:     "not-a-bech32-address",
		},
		{
			name:        "缺失 payer 和 signer",
			withMessage: false,
			granter:     appAnteTestRunOperator(t),
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			tx := buildTx(testCase.withMessage)
			provider, ok := tx.(anteinterfaces.ProtoTxProvider)
			require.True(t, ok, "SDK 标准交易必须暴露原始 ProtoTx")
			provider.GetProtoTx().AuthInfo.Fee.Granter = testCase.granter
			calledNext := false
			handler := newPlatformExecutorAnteHandlerWithCodecForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			}, appAnteTestCodec())

			// SDK wrapper 的 FeePayer/FeeGranter 方法对非法 Bech32 会 panic，且无 signer 时会访问 signers[0]；
			// Origins guard 位于官方 ValidateBasic 之前，必须从原始 protobuf 安全解码并把畸形元数据转换成确定性错误。
			var handlerErr error
			require.NotPanics(t, func() {
				_, handlerErr = handler(sdk.Context{}, tx, false)
			})
			require.Error(t, handlerErr)
			require.True(t, sdkerrors.ErrInvalidRequest.Is(handlerErr) || sdkerrors.ErrInvalidAddress.Is(handlerErr), "malformed fee metadata should be a deterministic request/address error: %v", handlerErr)
			require.False(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteReadsRealSDKTransactionSigners(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig(bankmodule.AppModuleBasic{})
	builder := encodingConfig.TxConfig.NewTxBuilder()
	executor := appAnteTestRunOperator(t)
	executorBytes := appAnteTestAddressBytes(t, executor)
	cosmosExecutor, err := sdk.Bech32ifyAddressBytes("cosmos", executorBytes)
	require.NoError(t, err)
	recipientBytes := appAnteTestAddressBytes(t, appAnteTestAddress(t, 32))
	cosmosRecipient, err := sdk.Bech32ifyAddressBytes("cosmos", recipientBytes)
	require.NoError(t, err)
	require.NoError(t, builder.SetMsgs(&banktypes.MsgSend{
		FromAddress: cosmosExecutor,
		ToAddress:   cosmosRecipient,
		Amount:      sdk.NewCoins(sdk.NewInt64Coin(amount.BaseDenom, 1)),
	}))
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// Cosmos SDK 标准 TxConfig 生成的交易必须满足最小 GetSigners 接口；本测试锁住生产解码类型，
	// 避免权限测试只在自定义 fake 上通过、上线后却因类型断言不匹配而拒绝全部交易。
	_, err = handler(sdk.Context{}, builder.GetTx(), false)

	require.ErrorContains(t, err, "platform executor")
	require.True(t, sdkerrors.ErrUnauthorized.Is(err), "real SDK executor bank send should be unauthorized: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteAllowsOnlyNativeAndDirectEVMFactWritebacks(t *testing.T) {
	runExecutor := appAnteTestRunOperator(t)
	resourceExecutor := appAnteTestResourceOperator(t)
	resourcePayout := common.BytesToAddress(appAnteTestAddressBytes(t, resourceExecutor))
	runStatusCalldata, err := originsprecompile.RunABI.Pack("updateRunStatus", uint64(1), runtypes.RunStatusRunning)
	require.NoError(t, err)
	runUsageCalldata, err := originsprecompile.RunABI.Pack(
		"recordRunUsage", uint64(1), uint64(1), uint64(10), uint64(20), [32]byte{2},
	)
	require.NoError(t, err)
	createAgentRunForCalldata, err := originsprecompile.RunABI.Pack(
		"createAgentRunFor",
		common.HexToAddress("0x3333333333333333333333333333333333333333"),
		uint64(1),
		[32]byte{2},
		"ipfs://delegated-input",
	)
	require.NoError(t, err)
	// 完成消息只提交序号和累计用量；实际 OR 金额始终由链上价格快照计算。
	runResultCalldata, err := originsprecompile.RunABI.Pack(
		"completeRunResult", uint64(1), "ipfs://result", [32]byte{2}, uint64(1), uint64(10), uint64(20),
	)
	require.NoError(t, err)
	leaseActivationCalldata, err := originsprecompile.ResourceABI.Pack("activateLease", uint64(1))
	require.NoError(t, err)
	leaseCancellationCalldata, err := originsprecompile.ResourceABI.Pack("cancelLease", uint64(1))
	require.NoError(t, err)
	leaseTerminationCalldata, err := originsprecompile.ResourceABI.Pack(
		"terminateLease", uint64(1), resourcetypes.TerminationReasonProviderFault,
	)
	require.NoError(t, err)
	resourceRegistrationCalldata, err := originsprecompile.ResourceABI.Pack(
		"registerResource",
		"Official H100",
		"ap-southeast",
		"H100 80G x 1",
		resourcePayout,
		big.NewInt(100),
		big.NewInt(1000),
		uint32(2),
	)
	require.NoError(t, err)
	resourceUpdateCalldata, err := originsprecompile.ResourceABI.Pack(
		"updateResource",
		uint64(1),
		"Official H100 Updated",
		"ap-southeast",
		"H100 80G x 1",
		resourcePayout,
		big.NewInt(120),
		big.NewInt(1200),
		resourcetypes.ResourceStatusAvailable,
		uint32(2),
	)
	require.NoError(t, err)
	testCases := []struct {
		name   string
		signer string
		msg    sdk.Msg
	}{
		{name: "native update Run status", signer: runExecutor, msg: &runtypes.MsgUpdateRunStatus{Operator: runExecutor, RunId: 1, Status: runtypes.RunStatusRunning}},
		// Bech32 规范允许整串大写表示同一账户；事实白名单必须按地址身份比较，不能把合法大写 operator 误拒。
		{name: "native uppercase Run operator", signer: runExecutor, msg: &runtypes.MsgUpdateRunStatus{Operator: strings.ToUpper(runExecutor), RunId: 1, Status: runtypes.RunStatusRunning}},
		{name: "native record Run usage", signer: runExecutor, msg: &runtypes.MsgRecordRunUsage{Operator: runExecutor, RunId: 1, UsageSequence: 1, CumulativeInputTokens: 10, ResultHash: "0x" + strings.Repeat("11", 32)}},
		{name: "native create Agent Run for authorized user", signer: runExecutor, msg: &runtypes.MsgCreateAgentRunFor{Operator: runExecutor, Creator: appAnteTestAddress(t, 33), AgentId: 1, InputHash: "0x" + strings.Repeat("11", 32), InputUri: "ipfs://delegated-input"}},
		{name: "native complete Run result", signer: runExecutor, msg: &runtypes.MsgCompleteRunResult{Operator: runExecutor, RunId: 1, ResultUri: "ipfs://result", ResultHash: "0x" + strings.Repeat("11", 32), UsageSequence: 1, CumulativeInputTokens: 10}},
		{name: "native activate Lease", signer: resourceExecutor, msg: &resourcetypes.MsgActivateLease{Operator: resourceExecutor, LeaseId: 1}},
		{name: "native uppercase Resource operator", signer: resourceExecutor, msg: &resourcetypes.MsgActivateLease{Operator: strings.ToUpper(resourceExecutor), LeaseId: 1}},
		{name: "native cancel created Lease", signer: resourceExecutor, msg: &resourcetypes.MsgCancelLease{Creator: resourceExecutor, LeaseId: 1}},
		{name: "native terminate Lease", signer: resourceExecutor, msg: &resourcetypes.MsgTerminateLease{Operator: resourceExecutor, LeaseId: 1, Reason: resourcetypes.TerminationReasonProviderFault}},
		// Resource Operator 既是履约执行器也是唯一官方卖方；目录管理可指定独立收款钱包，但不会授予该钱包管理权。
		{name: "native register official Resource", signer: resourceExecutor, msg: &resourcetypes.MsgRegisterResource{Creator: resourceExecutor, Name: "Official H100", Region: "ap-southeast", SpecSummary: "H100 80G x 1", PayoutAddress: resourceExecutor, MonthlyPriceUor: sdk.NewInt64Coin(amount.BaseDenom, 100), YearlyPriceUor: sdk.NewInt64Coin(amount.BaseDenom, 1000), CapacitySlots: 2}},
		{name: "native update official Resource", signer: resourceExecutor, msg: &resourcetypes.MsgUpdateResource{Creator: resourceExecutor, ResourceId: 1, Name: "Official H100 Updated", Region: "ap-southeast", SpecSummary: "H100 80G x 1", PayoutAddress: resourceExecutor, MonthlyPriceUor: sdk.NewInt64Coin(amount.BaseDenom, 120), YearlyPriceUor: sdk.NewInt64Coin(amount.BaseDenom, 1200), Status: resourcetypes.ResourceStatusAvailable, CapacitySlots: 2}},
		{name: "direct EVM update Run status", signer: runExecutor, msg: appAnteTestEthereumMsg(originsprecompile.RunAddress, runStatusCalldata)},
		{name: "direct EVM record Run usage", signer: runExecutor, msg: appAnteTestEthereumMsg(originsprecompile.RunAddress, runUsageCalldata)},
		{name: "direct EVM create Agent Run for authorized user", signer: runExecutor, msg: appAnteTestEthereumMsg(originsprecompile.RunAddress, createAgentRunForCalldata)},
		{name: "direct EVM complete Run result", signer: runExecutor, msg: appAnteTestEthereumMsg(originsprecompile.RunAddress, runResultCalldata)},
		{name: "direct EVM activate Lease", signer: resourceExecutor, msg: appAnteTestEthereumMsg(originsprecompile.ResourceAddress, leaseActivationCalldata)},
		{name: "direct EVM cancel created Lease", signer: resourceExecutor, msg: appAnteTestEthereumMsg(originsprecompile.ResourceAddress, leaseCancellationCalldata)},
		{name: "direct EVM terminate Lease", signer: resourceExecutor, msg: appAnteTestEthereumMsg(originsprecompile.ResourceAddress, leaseTerminationCalldata)},
		{name: "direct EVM register official Resource", signer: resourceExecutor, msg: appAnteTestEthereumMsg(originsprecompile.ResourceAddress, resourceRegistrationCalldata)},
		{name: "direct EVM update official Resource", signer: resourceExecutor, msg: appAnteTestEthereumMsg(originsprecompile.ResourceAddress, resourceUpdateCalldata)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			calledNext := false
			handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
				calledNext = true
				return ctx, nil
			})

			_, err := handler(sdk.Context{}, platformExecutorTestTx{
				msgs:    []sdk.Msg{testCase.msg},
				signers: [][]byte{appAnteTestAddressBytes(t, testCase.signer)},
			}, false)

			require.NoError(t, err)
			require.True(t, calledNext)
		})
	}
}

func TestPlatformExecutorAnteRejectsRemovedUpdateLeaseStatusSelector(t *testing.T) {
	// 旧通用状态入口允许调用方提交任意目标状态；v5 改为激活直接付款等专用动作后，
	// 历史 selector 即使直接发往 Resource precompile 也不能再被执行器白名单接受。
	oldSelector := crypto.Keccak256([]byte("update" + "LeaseStatus(uint64,string)"))[:4]
	msg := appAnteTestEthereumMsg(originsprecompile.ResourceAddress, oldSelector)
	require.False(t, isAllowedPlatformExecutorEVMFactMessage(msg))
}

func TestPlatformExecutorAnteRejectsRemovedSubmitRunResultSelector(t *testing.T) {
	// 旧 selector 即使直接发往 Run precompile 也不再是执行器事实回写，
	// 防止历史客户端在 ABI 更新后继续尝试进入已删除的两阶段结算路径。
	// 拼接已删除的方法名，既保留旧 selector 的拒绝回归，又避免静态协议扫描把它误认为现行入口。
	oldSelector := crypto.Keccak256([]byte("submit" + "RunResult(uint64,string,bytes32,uint64,uint64)"))[:4]
	msg := appAnteTestEthereumMsg(originsprecompile.RunAddress, oldSelector)
	require.False(t, isAllowedPlatformExecutorEVMFactMessage(msg))
}

func TestPlatformExecutorAnteFailsClosedWhenTransactionSignersCannotBeRead(t *testing.T) {
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	_, err := handler(sdk.Context{}, platformExecutorTestTx{signerErr: errors.New("broken signer metadata")}, false)

	require.ErrorContains(t, err, "signers")
	require.True(t, sdkerrors.ErrInvalidRequest.Is(err), "unreadable signer metadata should be invalid request: %v", err)
	require.False(t, calledNext)
}

func TestPlatformExecutorAnteAllowsNormalActiveUserMessage(t *testing.T) {
	normalCreator := appAnteTestAddress(t, 3)
	calledNext := false
	handler := newPlatformExecutorAnteHandlerForTest(t, func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	})

	// 普通用户注册 Workflow 属于正常业务路径；ante 兜底只拦平台执行器，不改变用户交易行为。
	_, err := handler(sdk.Context{}, platformExecutorTestTx{
		msgs: []sdk.Msg{
			&registrytypes.MsgRegisterWorkflow{
				Creator:   normalCreator,
				Name:      "Normal Workflow",
				PriceUor:  sdk.NewInt64Coin(amount.BaseDenom, 1),
				StepCount: 1,
			},
		},
		signers: [][]byte{appAnteTestAddressBytes(t, normalCreator)},
	}, false)

	require.NoError(t, err)
	require.True(t, calledNext)
}

func mustPackAnteTestMsg(t *testing.T, msg sdk.Msg) *codectypes.Any {
	t.Helper()

	// authz.MsgExec 在 ante 中通过 Any 的 cached value 读取嵌套 sdk.Msg；
	// 使用 SDK 的 NewAnyWithValue 可以模拟真实解码后的缓存状态。
	anyMsg, err := codectypes.NewAnyWithValue(msg)
	require.NoError(t, err)
	return anyMsg
}

func appAnteTestCodec() codec.Codec {
	// 测试 Codec 使用与生产相同的 origins 账户前缀，并注册 Bank 与三类业务 Msg；
	// authz granter 必须通过 protobuf signer 注解提取，不能由测试手工伪造 actor 清单。
	interfaceRegistry := codectestutil.CodecOptions{
		AccAddressPrefix: "origins",
		ValAddressPrefix: "originsvaloper",
	}.NewInterfaceRegistry()
	std.RegisterInterfaces(interfaceRegistry)
	sdkmodule.NewBasicManager(
		bankmodule.AppModuleBasic{},
		registrymodule.AppModule{},
		resourcemodule.AppModule{},
		runmodule.AppModule{},
		evmmodule.AppModuleBasic{},
	).RegisterInterfaces(interfaceRegistry)
	return codec.NewProtoCodec(interfaceRegistry)
}

func appAnteTestAddress(t *testing.T, seed byte) string {
	t.Helper()

	addr := make(sdk.AccAddress, 20)
	for i := range addr {
		addr[i] = seed
	}
	bech32, err := sdk.Bech32ifyAddressBytes("origins", addr)
	require.NoError(t, err)
	return bech32
}

// 签名、地址推导和权限检查必须使用同一身份。每个测试进程只生成一次密钥，
// 并发用例通过 sync.OnceValues 共享结果，进程退出后不保留任何签名材料。
var appAnteTestRunKey = sync.OnceValues(crypto.GenerateKey)

// appAnteTestRunOperator 将本次测试的 EVM 签名地址转换成链上执行器地址。
func appAnteTestRunOperator(t *testing.T) string {
	t.Helper()
	privateKey, err := appAnteTestRunKey()
	require.NoError(t, err)
	address, err := sdk.Bech32ifyAddressBytes("origins", crypto.PubkeyToAddress(privateKey.PublicKey).Bytes())
	require.NoError(t, err)
	return address
}

// appAnteTestResourceOperator 是测试显式配置的当前 Resource Operator。
func appAnteTestResourceOperator(t *testing.T) string {
	t.Helper()
	return appAnteTestAddress(t, 0x5c)
}

// appAnteTestExecutorProvider 模拟生产 App 每个区块从 Run/Resource Params 读取当前 Operator。
func appAnteTestExecutorProvider(t *testing.T) platformExecutorAddressProvider {
	t.Helper()
	runOperator := appAnteTestRunOperator(t)
	resourceOperator := appAnteTestResourceOperator(t)
	return func(_ sdk.Context) []string {
		return []string{runOperator, resourceOperator}
	}
}

func newPlatformExecutorAnteHandlerForTest(
	t *testing.T,
	next sdk.AnteHandler,
	providers ...platformExecutorAddressProvider,
) sdk.AnteHandler {
	t.Helper()
	allProviders := append([]platformExecutorAddressProvider{appAnteTestExecutorProvider(t)}, providers...)
	return newPlatformExecutorAnteHandler(next, allProviders...)
}

func newPlatformExecutorAnteHandlerWithCodecForTest(
	t *testing.T,
	next sdk.AnteHandler,
	cdc codec.Codec,
	providers ...platformExecutorAddressProvider,
) sdk.AnteHandler {
	t.Helper()
	allProviders := append([]platformExecutorAddressProvider{appAnteTestExecutorProvider(t)}, providers...)
	return newPlatformExecutorAnteHandlerWithCodec(next, cdc, allProviders...)
}

func appAnteTestAddressBytes(t *testing.T, address string) []byte {
	t.Helper()
	decoded, err := sdk.AccAddressFromBech32(address)
	require.NoError(t, err)
	return decoded
}

func appAnteTestEthereumMsg(to common.Address, input []byte) *evmtypes.MsgEthereumTx {
	// Ante 只需要检查目标地址、selector 和 value；签名账户由外层 platformExecutorTestTx 精确提供。
	return evmtypes.NewTx(&evmtypes.EvmTxArgs{
		Nonce:    0,
		GasLimit: 1_500_000,
		Input:    input,
		GasPrice: big.NewInt(1_000_000_000),
		ChainID:  big.NewInt(786002),
		Amount:   big.NewInt(0),
		To:       &to,
	})
}

func appAnteTestSignedExecutorEthereumMsg(t *testing.T, to common.Address, input []byte, forgedFrom string) *evmtypes.MsgEthereumTx {
	t.Helper()
	privateKey, err := appAnteTestRunKey()
	require.NoError(t, err)
	chainID := big.NewInt(786002)
	ethereumSigner := gethtypes.LatestSignerForChainID(chainID)
	transaction, err := gethtypes.SignNewTx(privateKey, ethereumSigner, &gethtypes.LegacyTx{
		Nonce:    0,
		GasPrice: big.NewInt(1_000_000_000),
		Gas:      1_500_000,
		To:       &to,
		Value:    big.NewInt(0),
		Data:     input,
	})
	require.NoError(t, err)

	message := &evmtypes.MsgEthereumTx{}
	require.NoError(t, message.FromSignedEthereumTx(transaction, ethereumSigner))
	require.Equal(t, appAnteTestAddressBytes(t, appAnteTestRunOperator(t)), message.From, "交易签名地址必须与测试注入的 Run 执行器一致")
	// 模拟恶意嵌套容器覆盖 protobuf From 字段；Raw RLP 的真实签名仍保持为平台执行器。
	message.From = appAnteTestAddressBytes(t, forgedFrom)
	return message
}

func appAnteTestSetCodeEthereumMsg(t *testing.T, to common.Address, input []byte) *evmtypes.MsgEthereumTx {
	t.Helper()
	return appAnteTestExecutorSetCodeEthereumMsg(t, to, input, common.HexToAddress("0x2222222222222222222222222222222222222222"))
}

func appAnteTestSetCodeClearEthereumMsg(t *testing.T, to common.Address, input []byte) *evmtypes.MsgEthereumTx {
	t.Helper()
	// EIP-7702 用零地址 authorization 清除 authority EOA 当前安装的 delegation code。
	return appAnteTestExecutorSetCodeEthereumMsg(t, to, input, common.Address{})
}

func appAnteTestExecutorSetCodeEthereumMsg(t *testing.T, to common.Address, input []byte, delegation common.Address) *evmtypes.MsgEthereumTx {
	t.Helper()
	privateKey, err := appAnteTestRunKey()
	require.NoError(t, err)
	authorization, err := gethtypes.SignSetCode(privateKey, gethtypes.SetCodeAuthorization{
		ChainID: *uint256.NewInt(786002),
		Address: delegation,
		Nonce:   0,
	})
	require.NoError(t, err)
	recoveredAuthority, err := authorization.Authority()
	require.NoError(t, err)
	require.Equal(t, appAnteTestAddressBytes(t, appAnteTestRunOperator(t)), recoveredAuthority.Bytes())

	// EIP-7702 SetCodeTx 会在执行目标 calldata 前应用 AuthList，单看 to/value/selector 会把额外账户代码状态变更误判成纯事实回写。
	chainID := big.NewInt(786002)
	ethereumSigner := gethtypes.LatestSignerForChainID(chainID)
	transaction, err := gethtypes.SignNewTx(privateKey, ethereumSigner, &gethtypes.SetCodeTx{
		ChainID:   uint256.NewInt(786002),
		Nonce:     0,
		GasTipCap: uint256.NewInt(1_000_000_000),
		GasFeeCap: uint256.NewInt(1_000_000_000),
		Gas:       1_500_000,
		To:        to,
		Value:     uint256.NewInt(0),
		Data:      input,
		AuthList:  []gethtypes.SetCodeAuthorization{authorization},
	})
	require.NoError(t, err)
	message := &evmtypes.MsgEthereumTx{}
	require.NoError(t, message.FromSignedEthereumTx(transaction, ethereumSigner))
	return message
}

func appAnteTestInvalidSetCodeEthereumMsg(to common.Address, input []byte) *evmtypes.MsgEthereumTx {
	transaction := gethtypes.NewTx(&gethtypes.SetCodeTx{
		ChainID:   uint256.NewInt(786002),
		GasTipCap: uint256.NewInt(1_000_000_000),
		GasFeeCap: uint256.NewInt(1_000_000_000),
		Gas:       1_500_000,
		To:        to,
		Value:     uint256.NewInt(0),
		Data:      input,
		// R/S/V 保持零值使 authority 无法恢复，精确模拟 Cosmos EVM 会忽略的无效授权项。
		AuthList: []gethtypes.SetCodeAuthorization{{
			ChainID: *uint256.NewInt(786002),
			Address: common.HexToAddress("0x3333333333333333333333333333333333333333"),
		}},
	})
	message := &evmtypes.MsgEthereumTx{}
	message.FromEthereumTx(transaction)
	return message
}
