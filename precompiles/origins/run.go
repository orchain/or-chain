package origins

import (
	"context"
	"fmt"
	"strconv"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"

	runtypes "orchain/x/run/types"
)

func (p Precompile) createRunAuthorization(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	owner, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	spendLimit, err := uorCoinAt(args, 0, "spendLimitUor")
	if err != nil {
		return nil, err
	}
	expiresAt, err := uint64ToInt64(args[1].(uint64), "expiresAt")
	if err != nil {
		return nil, err
	}
	response, err := p.keepers.Run.CreateRunAuthorization(ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: owner, SpendLimitUor: spendLimit, ExpiresAt: expiresAt, AllowPlatformRunCreation: args[2].(bool),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodCreateRunAuthorization); err != nil {
		return nil, err
	}
	authorization, err := p.keepers.RunKeeper.GetAuthorization(ctx, response.AuthorizationId)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitEvent(ctx, stateDB, eventRunAuthorizationCreated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(response.AuthorizationId),
	}, authorization.SpendLimitUor.Amount.BigInt(), uint64(authorization.ExpiresAt)); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(response.AuthorizationId)
}

func (p Precompile) updateRunAuthorization(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	owner, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	spendLimit, err := uorCoinAt(args, 1, "spendLimitUor")
	if err != nil {
		return nil, err
	}
	expiresAt, err := uint64ToInt64(args[2].(uint64), "expiresAt")
	if err != nil {
		return nil, err
	}
	authorizationID := args[0].(uint64)
	response, err := p.keepers.Run.UpdateRunAuthorization(ctx, &runtypes.MsgUpdateRunAuthorization{
		Owner: owner, AuthorizationId: authorizationID, SpendLimitUor: spendLimit, ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodUpdateRunAuthorization); err != nil {
		return nil, err
	}
	authorization, err := p.keepers.RunKeeper.GetAuthorization(ctx, authorizationID)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitEvent(ctx, stateDB, eventRunAuthorizationUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(authorizationID),
	}, authorization.SpendLimitUor.Amount.BigInt(), uint64(authorization.ExpiresAt)); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

// setPlatformRunCreation 把 EVM caller 固定映射为授权 owner，只允许用户本人切换当前授权的代建开关。
func (p Precompile) setPlatformRunCreation(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run msg server is nil")
	}
	owner, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	authorizationID := args[0].(uint64)
	allowed := args[1].(bool)
	response, err := p.keepers.Run.SetPlatformRunCreation(ctx, &runtypes.MsgSetPlatformRunCreation{
		Owner: owner, AuthorizationId: authorizationID, Allowed: allowed,
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodSetPlatformRunCreation); err != nil {
		return nil, err
	}
	if err := p.emitEvent(ctx, stateDB, eventPlatformRunCreationUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(authorizationID),
	}, allowed); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) revokeRunAuthorization(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	owner, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	authorizationID := args[0].(uint64)
	response, err := p.keepers.Run.RevokeRunAuthorization(ctx, &runtypes.MsgRevokeRunAuthorization{
		Owner: owner, AuthorizationId: authorizationID,
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodRevokeRunAuthorization); err != nil {
		return nil, err
	}
	authorization, err := p.keepers.RunKeeper.GetAuthorization(ctx, authorizationID)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitEvent(ctx, stateDB, eventRunAuthorizationRevoked, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(authorizationID),
	}, uint64(authorization.RevokedAt)); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) createAgentRun(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	response, err := p.keepers.Run.CreateAgentRun(ctx, &runtypes.MsgCreateAgentRun{
		Creator:   creator,
		AgentId:   args[0].(uint64),
		InputHash: bytes32Hex(args[1].([32]byte)),
		InputUri:  args[2].(string),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodCreateAgentRun); err != nil {
		return nil, err
	}
	run, err := p.keepers.RunKeeper.GetRun(ctx, response.RunId)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitRunCreated(ctx, stateDB, run); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(response.RunId)
}

// createAgentRunFor 把 EVM caller 映射为 Operator、显式 user 映射为 Run creator，最终权限仍由原生 Keeper 判定。
func (p Precompile) createAgentRunFor(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	creator, err := p.evmAddressToBech32(args[0].(common.Address))
	if err != nil {
		return nil, err
	}
	response, err := p.keepers.Run.CreateAgentRunFor(ctx, &runtypes.MsgCreateAgentRunFor{
		Operator:  operator,
		Creator:   creator,
		AgentId:   args[1].(uint64),
		InputHash: bytes32Hex(args[2].([32]byte)),
		InputUri:  args[3].(string),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodCreateAgentRunFor); err != nil {
		return nil, err
	}
	run, err := p.keepers.RunKeeper.GetRun(ctx, response.RunId)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitRunCreated(ctx, stateDB, run); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(response.RunId)
}

func (p Precompile) createWorkflowRun(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	response, err := p.keepers.Run.CreateWorkflowRun(ctx, &runtypes.MsgCreateWorkflowRun{
		Creator:    creator,
		WorkflowId: args[0].(uint64),
		InputHash:  bytes32Hex(args[1].([32]byte)),
		InputUri:   args[2].(string),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodCreateWorkflowRun); err != nil {
		return nil, err
	}
	run, err := p.keepers.RunKeeper.GetRun(ctx, response.RunId)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitRunCreated(ctx, stateDB, run); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(response.RunId)
}

func (p Precompile) emitRunCreated(
	ctx sdk.Context,
	stateDB vm.StateDB,
	run runtypes.Run,
) error {
	creator, err := p.bech32ToEVMAddress(run.Creator)
	if err != nil {
		return err
	}
	payee, err := p.bech32ToEVMAddress(run.Payee)
	if err != nil {
		return err
	}
	// RunCreated 公开授权编号与完整计费快照，但不再表达任何预算托管金额。
	return p.emitEvent(ctx, stateDB, eventRunCreated, []common.Hash{
		addressTopic(creator),
		addressTopic(payee),
		uint64Topic(run.RunId),
	},
		run.AuthorizationId,
		run.TargetId,
		run.RunType,
		run.PriceUor.Amount.BigInt(),
		run.BillingMode,
		run.BaseUor.Amount.BigInt(),
		run.InputTokenRateUor.Amount.BigInt(),
		run.OutputTokenRateUor.Amount.BigInt(),
		run.TokenRateUnit,
	)
}

func (p Precompile) updateRunStatus(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run msg server is nil")
	}
	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	runID := args[0].(uint64)
	status := args[1].(string)
	// Run 进度只保留离散状态；预编译不再接收或推导百分比，避免 EVM ABI
	// 与 Cosmos 消息产生两套可互相矛盾的进度表达。
	response, err := p.keepers.Run.UpdateRunStatus(ctx, &runtypes.MsgUpdateRunStatus{
		Operator: operator,
		RunId:    runID,
		Status:   status,
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodUpdateRunStatus); err != nil {
		return nil, err
	}
	if err := p.emitEvent(ctx, stateDB, eventRunStatusUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(runID),
	}, status); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) recordRunUsage(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	runID := args[0].(uint64)
	usageSequence := args[1].(uint64)
	response, err := p.keepers.Run.RecordRunUsage(ctx, &runtypes.MsgRecordRunUsage{
		Operator:               operator,
		RunId:                  runID,
		UsageSequence:          usageSequence,
		CumulativeInputTokens:  args[2].(uint64),
		CumulativeOutputTokens: args[3].(uint64),
		ResultHash:             bytes32Hex(args[4].([32]byte)),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodRecordRunUsage); err != nil {
		return nil, err
	}
	if err := p.emitRunUsageCharged(ctx, stateDB, runID, usageSequence); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) completeRunResult(
	ctx sdk.Context,
	stateDB vm.StateDB,
	contract *vm.Contract,
	method *abi.Method,
	args []interface{},
) ([]byte, error) {
	if p.keepers.Run == nil || p.keepers.RunKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run keeper or msg server is nil")
	}
	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	runID := args[0].(uint64)
	usageSequence := args[3].(uint64)
	// 真实 DeliverTx 上下文始终注入 EventManager；直接调用 handler 的单元测试或
	// 其他内嵌调用可能传入零值 sdk.Context。这里补齐事件管理器，既防止空指针，也让消息层
	// 与预编译层共享同一个事件增量窗口。
	if ctx.EventManager() == nil {
		ctx = ctx.WithEventManager(sdk.NewEventManager())
	}
	// 记录消息执行前已有的 SDK 事件数量。keeper 只有在本次调用真实新增扣费时
	// 才会发出 run_usage_charged；使用事件增量同步 EVM receipt，可避免在 operator 权限校验前
	// 提前读取 Run，也不会把同一 usage_sequence 的幂等重试误报成重复扣费。
	eventCountBefore := len(ctx.EventManager().Events())
	response, err := p.keepers.Run.CompleteRunResult(ctx, &runtypes.MsgCompleteRunResult{
		Operator:               operator,
		RunId:                  runID,
		ResultUri:              args[1].(string),
		ResultHash:             bytes32Hex(args[2].([32]byte)),
		UsageSequence:          usageSequence,
		CumulativeInputTokens:  args[4].(uint64),
		CumulativeOutputTokens: args[5].(uint64),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(response, methodCompleteRunResult); err != nil {
		return nil, err
	}
	for _, event := range ctx.EventManager().Events()[eventCountBefore:] {
		if event.Type != runtypes.EventTypeRunUsageCharged {
			continue
		}
		// Fixed 完成由 keeper 写入 sequence=0；Token 完成使用消息中的累计序号。
		// 这里以 keeper 事件里的序号为准，确保 EVM 日志与共识层审计记录完全一致。
		sequenceText, ok := eventAttributeValue(event, runtypes.AttributeKeyUsageSequence)
		if !ok {
			return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: run usage charge event missing usage sequence")
		}
		sequence, parseErr := strconv.ParseUint(sequenceText, 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: invalid run usage charge sequence %q: %w", sequenceText, parseErr)
		}
		if err := p.emitRunUsageCharged(ctx, stateDB, runID, sequence); err != nil {
			return nil, err
		}
	}
	// 完成消息已在 keeper 中把 Run 写为 completed；EVM 日志只同步这个离散状态，
	// 不再附带人为固定的 100%，从而与精简后的公开 ABI 保持一致。
	if err := p.emitEvent(ctx, stateDB, eventRunStatusUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(runID),
	}, runtypes.RunStatusCompleted); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

// eventAttributeValue 从 Cosmos SDK 事件读取指定属性。
// 该函数只读取本次交易内存中的事件，不访问链上状态，因此不会改变业务校验顺序。
func eventAttributeValue(event sdk.Event, key string) (string, bool) {
	for _, attribute := range event.Attributes {
		if attribute.Key == key {
			return attribute.Value, true
		}
	}
	return "", false
}

func (p Precompile) emitRunUsageCharged(
	ctx sdk.Context,
	stateDB vm.StateDB,
	runID uint64,
	usageSequence uint64,
) error {
	run, err := p.keepers.RunKeeper.GetRun(ctx, runID)
	if err != nil {
		return normalizeError(err)
	}
	charge, err := p.keepers.RunKeeper.GetRunUsageCharge(ctx, collections.Join(runID, usageSequence))
	if err != nil {
		return normalizeError(err)
	}
	owner, err := p.bech32ToEVMAddress(run.Creator)
	if err != nil {
		return err
	}
	payee, err := p.bech32ToEVMAddress(run.Payee)
	if err != nil {
		return err
	}
	return p.emitEvent(ctx, stateDB, eventRunUsageCharged, []common.Hash{
		addressTopic(owner),
		addressTopic(payee),
		uint64Topic(runID),
	},
		charge.AuthorizationId,
		charge.UsageSequence,
		charge.ChargedUor.Amount.BigInt(),
		charge.RunChargedUor.Amount.BigInt(),
		charge.AuthorizationSpentUor.Amount.BigInt(),
		charge.CumulativeInputTokens,
		charge.CumulativeOutputTokens,
	)
}

// RunKeeperForPrecompile 描述 Run precompile 生成审计事件所需的最小只读接口。
type RunKeeperForPrecompile interface {
	GetRun(context.Context, uint64) (runtypes.Run, error)
	GetAuthorization(context.Context, uint64) (runtypes.RunSpendAuthorization, error)
	GetRunUsageCharge(context.Context, collections.Pair[uint64, uint64]) (runtypes.RunUsageCharge, error)
}
