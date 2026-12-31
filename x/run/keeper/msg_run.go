package keeper

import (
	"context"
	"math"
	"strconv"
	"strings"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/types"
)

// CreateAgentRun 读取 Agent 计费和 owner 快照，并绑定用户当前全局授权。
func (m msgServer) CreateAgentRun(ctx context.Context, msg *types.MsgCreateAgentRun) (*types.MsgCreateAgentRunResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateCreateAgentRunMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}
	if err := m.requireRegistryKeeper(); err != nil {
		return nil, err
	}

	agent, err := m.registryKeeper.GetAgent(ctx, msg.AgentId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRegistryAgentForRun(m.addressCodec, msg.AgentId, agent); err != nil {
		return nil, err
	}
	if agent.Status != registrytypes.RegistryStatusActive {
		return nil, types.ErrInvalidState.Wrap("agent must be active")
	}
	price, minimumCharge, snapshot, err := agentRunBillingSnapshot(agent)
	if err != nil {
		return nil, err
	}
	runID, err := m.createRun(
		ctx,
		msg.Creator,
		agent.Owner,
		types.RunTypeAgent,
		msg.AgentId,
		msg.InputHash,
		msg.InputUri,
		price,
		minimumCharge,
		snapshot,
		params.RunTimeoutSeconds,
	)
	if err != nil {
		return nil, err
	}
	return &types.MsgCreateAgentRunResponse{RunId: runID}, nil
}

// CreateAgentRunFor 允许当前 Run Operator 为已开启代建权限的用户创建 Agent Run；
// Operator 只承担交易 Gas，Run 所有权、消费授权和业务扣款始终归 creator 用户。
func (m msgServer) CreateAgentRunFor(
	ctx context.Context,
	msg *types.MsgCreateAgentRunFor,
) (*types.MsgCreateAgentRunForResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := validateOperator(m.addressCodec, params, msg.Operator); err != nil {
		return nil, err
	}
	creator, err := canonicalAddress(m.addressCodec, "creator", msg.Creator)
	if err != nil {
		return nil, err
	}
	authorization, err := m.GetCurrentAuthorization(ctx, creator)
	if err != nil {
		return nil, err
	}
	if !authorization.AllowPlatformRunCreation {
		return nil, types.ErrUnauthorized.Wrap("owner has disabled platform run creation")
	}

	// 复用用户自建入口，使 Agent 状态、价格快照、最低费用、余额和授权状态只有一套权威实现。
	created, err := m.CreateAgentRun(ctx, &types.MsgCreateAgentRun{
		Creator:   creator,
		AgentId:   msg.AgentId,
		InputHash: msg.InputHash,
		InputUri:  msg.InputUri,
	})
	if err != nil {
		return nil, err
	}
	return &types.MsgCreateAgentRunForResponse{RunId: created.RunId}, nil
}

// CreateWorkflowRun 保存 Workflow 固定价格和 owner 快照，并绑定用户当前全局授权。
func (m msgServer) CreateWorkflowRun(ctx context.Context, msg *types.MsgCreateWorkflowRun) (*types.MsgCreateWorkflowRunResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateCreateWorkflowRunMsg(m.addressCodec, params, msg); err != nil {
		return nil, err
	}
	if err := m.requireRegistryKeeper(); err != nil {
		return nil, err
	}

	workflow, err := m.registryKeeper.GetWorkflow(ctx, msg.WorkflowId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRegistryWorkflowForRun(m.addressCodec, msg.WorkflowId, workflow); err != nil {
		return nil, err
	}
	if workflow.Status != registrytypes.RegistryStatusActive {
		return nil, types.ErrInvalidState.Wrap("workflow must be active")
	}
	runID, err := m.createRun(
		ctx,
		msg.Creator,
		workflow.Owner,
		types.RunTypeWorkflow,
		msg.WorkflowId,
		msg.InputHash,
		msg.InputUri,
		workflow.PriceUor,
		workflow.PriceUor,
		fixedRunBillingSnapshot(),
		params.RunTimeoutSeconds,
	)
	if err != nil {
		return nil, err
	}
	return &types.MsgCreateWorkflowRunResponse{RunId: runID}, nil
}

func (m msgServer) createRun(
	ctx context.Context,
	creator string,
	payee string,
	runType string,
	targetID uint64,
	inputHash string,
	inputURI string,
	price sdk.Coin,
	minimumCharge sdk.Coin,
	snapshot runBillingSnapshot,
	runTimeoutSeconds uint64,
) (uint64, error) {
	canonicalCreator, err := canonicalAddress(m.addressCodec, "creator", creator)
	if err != nil {
		return 0, err
	}
	canonicalPayee, err := canonicalStoredAddress(m.addressCodec, "payee", payee)
	if err != nil {
		return 0, err
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	now := sdkCtx.BlockTime().Unix()
	createdHeight := sdkCtx.BlockHeight()
	if now < 0 || createdHeight < 0 {
		return 0, types.ErrInternal.Wrap("block time and height must not be negative")
	}
	expiresAt, err := calculateRunExpiresAt(now, runTimeoutSeconds)
	if err != nil {
		return 0, err
	}
	if err := m.ensureNextRunIDAvailable(ctx); err != nil {
		return 0, err
	}
	authorization, err := m.requireAuthorizationCapacityForRun(ctx, canonicalCreator, minimumCharge)
	if err != nil {
		return 0, err
	}
	runID, err := m.nextRunID(ctx)
	if err != nil {
		return 0, err
	}

	run := types.Run{
		RunId:              runID,
		AuthorizationId:    authorization.AuthorizationId,
		Creator:            canonicalCreator,
		Payee:              canonicalPayee,
		RunType:            runType,
		TargetId:           targetID,
		InputHash:          strings.ToLower(strings.TrimSpace(inputHash)),
		InputUri:           strings.TrimSpace(inputURI),
		PriceUor:           price,
		ChargedUor:         amount.ZeroUORCoin(),
		Status:             types.RunStatusPending,
		CreatedAt:          now,
		UpdatedAt:          now,
		CreatedHeight:      createdHeight,
		ExpiresAt:          expiresAt,
		BillingMode:        snapshot.BillingMode,
		BaseUor:            snapshot.BaseUor,
		InputTokenRateUor:  snapshot.InputTokenRateUor,
		OutputTokenRateUor: snapshot.OutputTokenRateUor,
		TokenRateUnit:      snapshot.TokenRateUnit,
		LastUsageSequence:  0,
	}
	if err := m.SetRun(ctx, run); err != nil {
		return 0, err
	}
	sdkCtx.EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeRunCreated,
		sdk.NewAttribute(types.AttributeKeyCreator, run.Creator),
		sdk.NewAttribute(types.AttributeKeyPayee, run.Payee),
		sdk.NewAttribute(types.AttributeKeyRunID, strconv.FormatUint(runID, 10)),
		sdk.NewAttribute(types.AttributeKeyAuthorizationID, strconv.FormatUint(run.AuthorizationId, 10)),
		sdk.NewAttribute(types.AttributeKeyRunType, runType),
		sdk.NewAttribute(types.AttributeKeyTargetID, strconv.FormatUint(targetID, 10)),
		sdk.NewAttribute(types.AttributeKeyStatus, run.Status),
		sdk.NewAttribute(types.AttributeKeyChargedUOR, run.ChargedUor.Amount.String()),
	))
	return runID, nil
}

// calculateRunExpiresAt 根据创建时间和当时的参数计算不可变绝对过期时间。
func calculateRunExpiresAt(createdAt int64, timeoutSeconds uint64) (int64, error) {
	if createdAt < 0 {
		return 0, types.ErrInternal.Wrap("run created_at must not be negative")
	}
	if timeoutSeconds == 0 {
		// 正常消息路径已经校验 Params；这里仍做防御，避免损坏参数生成一个创建即过期的 Run。
		return 0, types.ErrInternal.Wrap("run_timeout_seconds must be positive")
	}
	if timeoutSeconds > uint64(math.MaxInt64-createdAt) {
		// 先用剩余 int64 空间比较再做加法，避免 Unix 秒溢出回绕为负数。
		return 0, types.ErrOverflow.Wrap("run expires_at overflow")
	}
	return createdAt + int64(timeoutSeconds), nil
}

// requireAuthorizationCapacityForRun 在创建时做最低费用预检，但不移动或冻结任何 OR。
func (m msgServer) requireAuthorizationCapacityForRun(
	ctx context.Context,
	creator string,
	minimumCharge sdk.Coin,
) (types.RunSpendAuthorization, error) {
	if err := amount.ValidatePositiveUORCoin("minimum_charge_uor", minimumCharge); err != nil {
		return types.RunSpendAuthorization{}, types.ErrInternal.Wrap(err.Error())
	}
	authorization, err := m.GetCurrentAuthorization(ctx, creator)
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	now := sdk.UnwrapSDKContext(ctx).BlockTime()
	if status := AuthorizationStatus(authorization, now); status != types.AuthorizationStatusActive {
		return types.RunSpendAuthorization{}, types.ErrAuthorizationInactive.Wrapf("authorization is %s", status)
	}
	remaining, err := authorizationRemaining(authorization)
	if err != nil {
		return types.RunSpendAuthorization{}, err
	}
	if remaining.Amount.LT(minimumCharge.Amount) {
		return types.RunSpendAuthorization{}, types.ErrInsufficientBalance.Wrap("authorization remaining_uor cannot cover minimum charge")
	}
	if err := m.requireBankKeeper(); err != nil {
		return types.RunSpendAuthorization{}, err
	}
	creatorBytes, err := m.addressCodec.StringToBytes(creator)
	if err != nil {
		return types.RunSpendAuthorization{}, types.ErrInternal.Wrapf("invalid canonical creator: %v", err)
	}
	if m.bankKeeper.SpendableCoins(ctx, sdk.AccAddress(creatorBytes)).AmountOf(amount.BaseDenom).LT(minimumCharge.Amount) {
		return types.RunSpendAuthorization{}, types.ErrInsufficientBalance.Wrap("wallet spendable uor cannot cover minimum charge")
	}
	return authorization, nil
}

// UpdateRunStatus 只推进可验证的离散执行状态；failed 只记录失败事实，不移动已扣资金。
func (m msgServer) UpdateRunStatus(ctx context.Context, msg *types.MsgUpdateRunStatus) (*types.MsgUpdateRunStatusResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateStatusUpdateMsg(m.addressCodec, params, msg)
	if err != nil {
		return nil, err
	}
	if msg.Status == types.RunStatusCompleted {
		return nil, types.ErrInvalidState.Wrap("completed status must be set by complete result")
	}
	run, err := m.GetRun(ctx, msg.RunId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRunForMutation(m.addressCodec, params, run); err != nil {
		return nil, err
	}
	run, err = canonicalizeStoredRunActors(m.addressCodec, run)
	if err != nil {
		return nil, err
	}
	if run.Status == types.RunStatusCompleted || run.Status == types.RunStatusFailed {
		return nil, types.ErrAlreadySettled.Wrapf("run is already %s", run.Status)
	}
	if !canTransitionRunStatus(run.Status, msg.Status) {
		return nil, types.ErrInvalidState.Wrapf("cannot transition run from %s to %s", run.Status, msg.Status)
	}
	now, err := runMutationTime(ctx, run)
	if err != nil {
		return nil, err
	}
	if msg.Status != types.RunStatusFailed {
		// failed 是到期后唯一允许的状态转换，供 BeginBlock 和平台执行器收敛生命周期；
		// running 等非终结转换必须受固化 expires_at 约束，不能依赖有界超时队列是否已经轮到本记录。
		if err := ensureRunBeforeExpiry(run, now); err != nil {
			return nil, err
		}
	}
	run.Status = msg.Status
	run.Operator = canonicalOperator
	run.UpdatedAt = now
	if err := m.SetRun(ctx, run); err != nil {
		return nil, err
	}
	emitRunStatusUpdated(ctx, run)
	return &types.MsgUpdateRunStatusResponse{}, nil
}

// RecordRunUsage 记录 running Token Run 的新累计用量并直接扣除确定性增量。
func (m msgServer) RecordRunUsage(ctx context.Context, msg *types.MsgRecordRunUsage) (*types.MsgRecordRunUsageResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateRecordRunUsageMsg(m.addressCodec, params, msg)
	if err != nil {
		return nil, err
	}
	run, err := m.GetRun(ctx, msg.RunId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRunForMutation(m.addressCodec, params, run); err != nil {
		return nil, err
	}
	run, err = canonicalizeStoredRunActors(m.addressCodec, run)
	if err != nil {
		return nil, err
	}
	if run.Status != types.RunStatusRunning {
		return nil, types.ErrInvalidState.Wrap("run must be running to record usage")
	}
	if !runUsesTokenBillingSnapshot(run) {
		return nil, types.ErrInvalidState.Wrap("usage can only be recorded for token billing runs")
	}
	now, err := runMutationTime(ctx, run)
	if err != nil {
		return nil, err
	}
	// Token 用量上报会立即移动用户资金；必须在序号、金额计算和 Bank 调用前执行绝对截止检查。
	if err := ensureRunBeforeExpiry(run, now); err != nil {
		return nil, err
	}
	if run.LastUsageSequence == math.MaxUint64 {
		return nil, types.ErrOverflow.Wrap("last_usage_sequence overflow")
	}
	expectedSequence := run.LastUsageSequence + 1
	if msg.UsageSequence != expectedSequence {
		if msg.UsageSequence <= run.LastUsageSequence {
			exists, existsErr := m.RunUsageCharges.Has(ctx, collections.Join(run.RunId, msg.UsageSequence))
			if existsErr != nil {
				return nil, existsErr
			}
			if exists {
				return nil, types.ErrUsageAlreadyRecorded.Wrapf(
					"run_id %d usage_sequence %d",
					run.RunId,
					msg.UsageSequence,
				)
			}
		}
		return nil, types.ErrInvalidRequest.Wrapf("usage_sequence must equal %d", expectedSequence)
	}
	cumulative, delta, err := calculateTokenChargeDelta(
		run,
		msg.CumulativeInputTokens,
		msg.CumulativeOutputTokens,
	)
	if err != nil {
		return nil, err
	}
	if delta.IsZero() {
		return nil, types.ErrInvalidAmount.Wrap("new usage sequence must produce a positive charge delta")
	}
	run.Operator = canonicalOperator
	run, err = m.applyRunCharge(
		ctx,
		run,
		msg.UsageSequence,
		msg.CumulativeInputTokens,
		msg.CumulativeOutputTokens,
		msg.ResultHash,
		delta,
	)
	if err != nil {
		return nil, err
	}
	if !run.ChargedUor.Equal(cumulative) {
		return nil, types.ErrInternal.Wrap("stored run charge does not equal calculated cumulative charge")
	}
	return &types.MsgRecordRunUsageResponse{}, nil
}

// CompleteRunResult 原子完成结果；Fixed 扣一次快照价格，Token 扣最终增量或核对已扣最后一轮。
func (m msgServer) CompleteRunResult(ctx context.Context, msg *types.MsgCompleteRunResult) (*types.MsgCompleteRunResultResponse, error) {
	if msg == nil {
		return nil, types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	params, err := m.loadParams(ctx)
	if err != nil {
		return nil, err
	}
	canonicalOperator, err := validateCompleteResultMsg(m.addressCodec, params, msg)
	if err != nil {
		return nil, err
	}
	run, err := m.GetRun(ctx, msg.RunId)
	if err != nil {
		return nil, err
	}
	if err := validateStoredRunForMutation(m.addressCodec, params, run); err != nil {
		return nil, err
	}
	run, err = canonicalizeStoredRunActors(m.addressCodec, run)
	if err != nil {
		return nil, err
	}
	if run.Status == types.RunStatusCompleted || run.Status == types.RunStatusFailed {
		return nil, types.ErrAlreadySettled.Wrapf("run is already %s", run.Status)
	}
	if run.Status != types.RunStatusRunning {
		return nil, types.ErrInvalidState.Wrap("run must be running before completion")
	}
	now, err := runMutationTime(ctx, run)
	if err != nil {
		return nil, err
	}
	// 完成入口可能为 Fixed 或 Token Run 产生最终扣款；到达 expires_at 后必须先失败，
	// 不能因为 BeginBlock 每块只处理有限候选而在同一区块交易阶段继续结算。
	if err := ensureRunBeforeExpiry(run, now); err != nil {
		return nil, err
	}
	run.Operator = canonicalOperator

	if runUsesTokenBillingSnapshot(run) {
		if msg.UsageSequence == 0 || (msg.CumulativeInputTokens == 0 && msg.CumulativeOutputTokens == 0) {
			return nil, types.ErrInvalidRequest.Wrap("token completion requires positive sequence and cumulative usage")
		}
		switch {
		case run.LastUsageSequence < math.MaxUint64 && msg.UsageSequence == run.LastUsageSequence+1:
			cumulative, delta, err := calculateTokenChargeDelta(
				run,
				msg.CumulativeInputTokens,
				msg.CumulativeOutputTokens,
			)
			if err != nil {
				return nil, err
			}
			if delta.IsZero() {
				return nil, types.ErrInvalidAmount.Wrap("new final usage sequence must produce a positive charge delta")
			}
			run, err = m.applyRunCharge(
				ctx,
				run,
				msg.UsageSequence,
				msg.CumulativeInputTokens,
				msg.CumulativeOutputTokens,
				msg.ResultHash,
				delta,
			)
			if err != nil {
				return nil, err
			}
			if !run.ChargedUor.Equal(cumulative) {
				return nil, types.ErrInternal.Wrap("stored run charge does not equal final cumulative charge")
			}
		case msg.UsageSequence == run.LastUsageSequence:
			if msg.CumulativeInputTokens != run.InputTokens || msg.CumulativeOutputTokens != run.OutputTokens {
				return nil, types.ErrInvalidRequest.Wrap("final cumulative usage must match the last charged usage")
			}
			// 同序号完成只复用已经确认的累计 token 与费用，不能要求 Run 终态摘要等于最后一条消费流水摘要。
			// 例如多轮 Chat 的流水分别承诺每轮回答，而完成时 result_hash 承诺完整会话；二者语义不同且都由同一
			// 平台 Operator 回写。这里不创建新流水、不移动资金，原流水仍保持不可变，最终摘要只写入 Run 主记录。
		default:
			return nil, types.ErrInvalidRequest.Wrap("usage_sequence must be the last charged sequence or exactly the next sequence")
		}
	} else {
		if msg.UsageSequence != 0 || msg.CumulativeInputTokens != 0 || msg.CumulativeOutputTokens != 0 {
			return nil, types.ErrInvalidRequest.Wrap("fixed completion requires zero usage sequence and token counts")
		}
		run, err = m.applyRunCharge(ctx, run, 0, 0, 0, msg.ResultHash, run.PriceUor)
		if err != nil {
			return nil, err
		}
	}

	run.Status = types.RunStatusCompleted
	run.ResultUri = strings.TrimSpace(msg.ResultUri)
	run.ResultHash = strings.ToLower(strings.TrimSpace(msg.ResultHash))
	run.Operator = canonicalOperator
	run.UpdatedAt = now
	if err := m.SetRun(ctx, run); err != nil {
		return nil, err
	}
	emitRunStatusUpdated(ctx, run)
	return &types.MsgCompleteRunResultResponse{}, nil
}

func emitRunStatusUpdated(ctx context.Context, run types.Run) {
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
		types.EventTypeRunStatusUpdated,
		sdk.NewAttribute(types.AttributeKeyOperator, run.Operator),
		sdk.NewAttribute(types.AttributeKeyRunID, strconv.FormatUint(run.RunId, 10)),
		sdk.NewAttribute(types.AttributeKeyStatus, run.Status),
	))
}

func (m msgServer) requireRegistryKeeper() error {
	if m.registryKeeper == nil {
		return types.ErrInternal.Wrap("registry keeper is not configured")
	}
	return nil
}

func runMutationTime(ctx context.Context, run types.Run) (int64, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	now := sdkCtx.BlockTime().Unix()
	if now < 0 || now < run.CreatedAt || now < run.UpdatedAt ||
		sdkCtx.BlockHeight() < 0 || sdkCtx.BlockHeight() < run.CreatedHeight {
		return 0, types.ErrInternal.Wrap("block time and height cannot move backwards for run mutation")
	}
	return now, nil
}

// ensureRunBeforeExpiry 把 Run 创建时固化的 expires_at 作为所有非失败业务变更的绝对截止线。
// BeginBlock 为保护共识活性每块只处理固定数量的到期 Run，因此持久化 status 可能短暂滞后；
// 交易入口必须直接判断共识 BlockTime，不能把“尚未被队列改成 failed”误当作仍可执行或扣款。
func ensureRunBeforeExpiry(run types.Run, now int64) error {
	if now >= run.ExpiresAt {
		return types.ErrInvalidState.Wrapf(
			"run %d cannot mutate at block time %d at or after expires_at %d",
			run.RunId,
			now,
			run.ExpiresAt,
		)
	}
	return nil
}

type runBillingSnapshot struct {
	BillingMode        string
	BaseUor            sdk.Coin
	InputTokenRateUor  sdk.Coin
	OutputTokenRateUor sdk.Coin
	TokenRateUnit      uint64
}

func fixedRunBillingSnapshot() runBillingSnapshot {
	return runBillingSnapshot{
		BillingMode:        registrytypes.AgentBillingModeFixed,
		BaseUor:            amount.ZeroUORCoin(),
		InputTokenRateUor:  amount.ZeroUORCoin(),
		OutputTokenRateUor: amount.ZeroUORCoin(),
	}
}

func agentRunBillingSnapshot(agent registrytypes.Agent) (sdk.Coin, sdk.Coin, runBillingSnapshot, error) {
	if err := registrytypes.ValidateAgentBilling(
		agent.BillingMode,
		agent.PriceUor,
		agent.BaseUor,
		agent.InputTokenRateUor,
		agent.OutputTokenRateUor,
		agent.TokenRateUnit,
	); err != nil {
		return sdk.Coin{}, sdk.Coin{}, runBillingSnapshot{}, types.ErrInternal.Wrap(err.Error())
	}
	if registrytypes.IsTokenBillingAgent(agent) {
		minimumCharge := agent.BaseUor
		if minimumCharge.IsZero() {
			// 零基础费只表示账单不增加固定费用；任何有效 Token 用量经统一向上取整后至少为 1uor，
			// 因此创建阶段仍以 1uor 做授权和钱包预检，但不能把该值写入 Run 计费快照。
			minimumCharge = sdk.NewInt64Coin(amount.BaseDenom, 1)
		}
		return amount.ZeroUORCoin(), minimumCharge, runBillingSnapshot{
			BillingMode:        registrytypes.AgentBillingModeToken,
			BaseUor:            agent.BaseUor,
			InputTokenRateUor:  agent.InputTokenRateUor,
			OutputTokenRateUor: agent.OutputTokenRateUor,
			TokenRateUnit:      agent.TokenRateUnit,
		}, nil
	}
	return agent.PriceUor, agent.PriceUor, fixedRunBillingSnapshot(), nil
}

func runUsesTokenBillingSnapshot(run types.Run) bool {
	return registrytypes.NormalizeAgentBillingMode(run.BillingMode) == registrytypes.AgentBillingModeToken
}

func (m msgServer) loadParams(ctx context.Context) (types.Params, error) {
	params, err := m.Params.Get(ctx)
	if err != nil {
		return types.Params{}, types.ErrInternal.Wrapf("failed to load params: %v", err)
	}
	if err := params.Validate(); err != nil {
		return types.Params{}, types.ErrInternal.Wrap(err.Error())
	}
	return params, nil
}
