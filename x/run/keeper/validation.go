package keeper

import (
	"bytes"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/internal/platform"
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/types"
)

const evmAccountAddressLength = 20

var zeroEVMAccountAddress [evmAccountAddressLength]byte

// canonicalAddress 校验请求地址并返回 addressCodec 生成的唯一 Bech32 文本。
// Bech32 允许整串大写与整串小写表示同一账户；权限比较和新状态写入不能依赖调用方原始大小写。
func canonicalAddress(addressCodec address.Codec, label string, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", types.ErrInvalidRequest.Wrapf("%s cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: %v", label, err)
	}
	if len(addressBytes) != evmAccountAddressLength {
		// Run actor 会与固定 20 字节 EVM address 双向转换，codec 校验通过并不代表长度可映射。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: address must decode to %d bytes", label, evmAccountAddressLength)
	}
	if bytes.Equal(addressBytes, zeroEVMAccountAddress[:]) {
		// 全零地址虽然具有合法长度和 Bech32 校验和，但没有可用签名私钥；
		// creator 无法签署或承担可控扣费，operator 也无法完成授权回写，因此请求入口必须拒绝。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: address must not be zero", label)
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: cannot encode canonical address", label)
	}
	return canonical, nil
}

func validateAddress(addressCodec address.Codec, label string, value string) error {
	_, err := canonicalAddress(addressCodec, label, value)
	return err
}

// canonicalStoredAddress 规范化已落库 actor，并把失败归类为内部状态损坏，避免把历史坏状态误报成当前用户请求错误。
func canonicalStoredAddress(addressCodec address.Codec, label string, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		return "", types.ErrInternal.Wrapf("invalid stored %s: %v", label, err)
	}
	if len(addressBytes) != evmAccountAddressLength {
		return "", types.ErrInternal.Wrapf("invalid stored %s: address must decode to %d bytes", label, evmAccountAddressLength)
	}
	if bytes.Equal(addressBytes, zeroEVMAccountAddress[:]) {
		// 存量 creator/payee/operator 为零意味着扣款、收款或回写权限不可控制；
		// 必须按内部状态损坏处理，不能继续转账到不可恢复地址。
		return "", types.ErrInternal.Wrapf("invalid stored %s: address must not be zero", label)
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInternal.Wrapf("invalid stored %s: cannot encode canonical address", label)
	}
	return canonical, nil

}

func validateStoredAddress(addressCodec address.Codec, label string, value string) error {
	_, err := canonicalStoredAddress(addressCodec, label, value)
	return err
}

// storedAddressEquals 按解码后的 canonical 身份比较请求与存量 actor，兼容旧状态中的合法大写 Bech32 表示。
func storedAddressEquals(addressCodec address.Codec, label string, stored string, candidate string) (bool, error) {
	storedCanonical, err := canonicalStoredAddress(addressCodec, label, stored)
	if err != nil {
		return false, err
	}
	candidateCanonical, err := canonicalAddress(addressCodec, label, candidate)
	if err != nil {
		return false, err
	}
	return storedCanonical == candidateCanonical, nil
}

// canonicalizeStoredRunActors 返回 actor 已规范化的 Run 副本；调用方可安全用于查询响应、迁移导出或后续状态回写。
func canonicalizeStoredRunActors(addressCodec address.Codec, run types.Run) (types.Run, error) {
	var err error
	run.Creator, err = canonicalStoredAddress(addressCodec, "run creator", run.Creator)
	if err != nil {
		return types.Run{}, err
	}
	run.Payee, err = canonicalStoredAddress(addressCodec, "run payee", run.Payee)
	if err != nil {
		return types.Run{}, err
	}
	if run.Operator != "" {
		run.Operator, err = canonicalStoredAddress(addressCodec, "run operator", run.Operator)
		if err != nil {
			return types.Run{}, err
		}
	}
	return run, nil
}

// validateStoredRunForMutation 校验 Run 快照、直接扣费累计和生命周期字段。
func validateStoredRunForMutation(addressCodec address.Codec, _ types.Params, run types.Run) error {
	if err := validateStoredAddress(addressCodec, "run creator", run.Creator); err != nil {
		return err
	}
	if err := validateStoredAddress(addressCodec, "run payee", run.Payee); err != nil {
		return err
	}
	if !types.IsValidRunType(run.RunType) {
		return types.ErrInternal.Wrapf("invalid stored run_type: %s", run.RunType)
	}
	if run.TargetId == 0 {
		return types.ErrInternal.Wrap("invalid stored target_id: must be positive")
	}
	if run.AuthorizationId == 0 {
		return types.ErrInternal.Wrap("invalid stored authorization_id: must be positive")
	}
	if err := validateStoredTextLength("input_hash", run.InputHash, 128, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("input_uri", run.InputUri, 0, true); err != nil {
		return err
	}
	if run.CreatedAt < 0 || run.UpdatedAt < run.CreatedAt {
		return types.ErrInternal.Wrap("invalid stored run timestamps: created_at must be non-negative and updated_at must not precede it")
	}
	if run.ExpiresAt <= run.CreatedAt {
		// Run 的绝对过期时间是创建时固化的协议字段；缺失、等于或早于创建时间都表示主记录损坏。
		return types.ErrInternal.Wrap("invalid stored expires_at: must be greater than created_at")
	}
	if run.CreatedHeight < 0 {
		return types.ErrInternal.Wrap("invalid stored created_height: must not be negative")
	}
	if !types.IsValidRunStatus(run.Status) {
		return types.ErrInternal.Wrapf("invalid stored run status: %s", run.Status)
	}
	for _, field := range []struct {
		label string
		coin  sdk.Coin
	}{
		{label: "price_uor", coin: run.PriceUor},
		{label: "charged_uor", coin: run.ChargedUor},
	} {
		if err := amount.ValidateNonNegativeUORCoin(field.label, field.coin); err != nil {
			return types.ErrInternal.Wrapf("invalid stored %s: %v", field.label, err)
		}
	}

	if run.Status == types.RunStatusPending {
		if strings.TrimSpace(run.Operator) != "" {
			return types.ErrInternal.Wrap("invalid stored run operator: must be empty for pending status")
		}
	} else if err := validateStoredAddress(addressCodec, "run operator", run.Operator); err != nil {
		return err
	}

	billingMode := registrytypes.NormalizeAgentBillingMode(run.BillingMode)
	switch billingMode {
	case registrytypes.AgentBillingModeFixed:
		if err := amount.ValidatePositiveUORCoin("price_uor", run.PriceUor); err != nil {
			return types.ErrInternal.Wrapf("invalid stored fixed price_uor: %v", err)
		}
		if !run.BaseUor.Equal(amount.ZeroUORCoin()) ||
			!run.InputTokenRateUor.Equal(amount.ZeroUORCoin()) ||
			!run.OutputTokenRateUor.Equal(amount.ZeroUORCoin()) ||
			run.TokenRateUnit != 0 {
			return types.ErrInternal.Wrap("invalid stored fixed billing snapshot: token rates must be zero")
		}
		if run.InputTokens != 0 || run.OutputTokens != 0 {
			return types.ErrInternal.Wrap("invalid stored fixed billing result: token usage must be empty")
		}
		if run.LastUsageSequence != 0 {
			return types.ErrInternal.Wrap("invalid stored fixed last_usage_sequence: must be zero")
		}
		if run.Status == types.RunStatusCompleted {
			if !run.ChargedUor.Equal(run.PriceUor) {
				return types.ErrInternal.Wrap("invalid stored completed fixed charge: charged_uor must equal price_uor")
			}
		} else if !run.ChargedUor.IsZero() {
			// Fixed 任务只有成功交付结果时收费；pending/running/failed 都必须保持零累计。
			return types.ErrInternal.Wrap("invalid stored unfinished fixed charge: charged_uor must be zero")
		}
	case registrytypes.AgentBillingModeToken:
		if run.RunType != types.RunTypeAgent {
			return types.ErrInternal.Wrap("invalid stored token billing snapshot: only agent runs can use token billing")
		}
		// Token Run 可以不收基础费，但必须保存带 uor denom 的规范非负 Coin；
		// 两种 Token 费率仍保持正数约束，不能把零基础费扩展成零费率。
		if err := amount.ValidateNonNegativeUORCoin("base_uor", run.BaseUor); err != nil {
			return types.ErrInternal.Wrapf("invalid stored token billing snapshot: %v", err)
		}
		for _, field := range []struct {
			label string
			coin  sdk.Coin
		}{
			{label: "input_token_rate_uor", coin: run.InputTokenRateUor},
			{label: "output_token_rate_uor", coin: run.OutputTokenRateUor},
		} {
			if err := amount.ValidatePositiveUORCoin(field.label, field.coin); err != nil {
				return types.ErrInternal.Wrapf("invalid stored token billing snapshot: %v", err)
			}
		}
		if run.TokenRateUnit == 0 {
			return types.ErrInternal.Wrap("invalid stored token billing snapshot: token_rate_unit must be positive")
		}
		if !run.PriceUor.IsZero() {
			return types.ErrInternal.Wrap("invalid stored token billing snapshot: price_uor must be zero")
		}
		hasUsage := run.InputTokens != 0 || run.OutputTokens != 0
		if run.LastUsageSequence == 0 {
			if hasUsage || !run.ChargedUor.IsZero() {
				return types.ErrInternal.Wrap("invalid stored token usage: sequence zero requires zero usage and charge")
			}
		} else {
			if !hasUsage {
				return types.ErrInternal.Wrap("invalid stored token usage: positive sequence requires cumulative usage")
			}
			calculated, err := CalculateTokenCumulativeCharge(run, run.InputTokens, run.OutputTokens)
			if err != nil {
				return types.ErrInternal.Wrapf("invalid stored token charge: %v", err)
			}
			if !run.ChargedUor.Equal(calculated) {
				return types.ErrInternal.Wrap("invalid stored token charge: charged_uor does not match cumulative usage")
			}
		}
	default:
		return types.ErrInternal.Wrapf("invalid stored billing_mode: %s", run.BillingMode)
	}

	resultState := run.Status == types.RunStatusCompleted
	if resultState {
		if err := validateStoredTextLength("result_uri", run.ResultUri, 0, true); err != nil {
			return err
		}
		if err := validateStoredTextLength("result_hash", run.ResultHash, 128, true); err != nil {
			return err
		}
	} else if run.ResultUri != "" || run.ResultHash != "" {
		return types.ErrInternal.Wrap("invalid stored result metadata: must be empty before completion")
	}
	return nil
}

func validateStoredRunForRead(addressCodec address.Codec, params types.Params, run types.Run) error {
	return validateStoredRunForMutation(addressCodec, params, run)
}

func validateStoredRegistryAgentForRun(addressCodec address.Codec, expectedID uint64, agent registrytypes.Agent) error {
	if agent.AgentId != expectedID {
		// Run.target_id 必须和定价/收款快照来源的 Registry value 主键一致，禁止 key/value 漂移后继续扣款。
		return types.ErrInternal.Wrapf("invalid stored agent_id: requested %d value %d", expectedID, agent.AgentId)
	}
	if err := validateStoredAddress(addressCodec, "agent owner", agent.Owner); err != nil {
		return err
	}
	if strings.TrimSpace(agent.Name) == "" || strings.TrimSpace(agent.AgentType) == "" {
		return types.ErrInternal.Wrap("invalid stored agent: name and agent_type are required")
	}
	if err := registrytypes.ValidateAgentBilling(agent.BillingMode, agent.PriceUor, agent.BaseUor, agent.InputTokenRateUor, agent.OutputTokenRateUor, agent.TokenRateUnit); err != nil {
		return types.ErrInternal.Wrapf("invalid stored agent billing: %v", err)
	}
	if !registrytypes.IsValidRegistryStatus(agent.Status) {
		return types.ErrInternal.Wrapf("invalid stored agent status: %s", agent.Status)
	}
	return nil
}

func validateStoredRegistryWorkflowForRun(addressCodec address.Codec, expectedID uint64, workflow registrytypes.Workflow) error {
	if workflow.WorkflowId != expectedID {
		return types.ErrInternal.Wrapf("invalid stored workflow_id: requested %d value %d", expectedID, workflow.WorkflowId)
	}
	if err := validateStoredAddress(addressCodec, "workflow owner", workflow.Owner); err != nil {
		return err
	}
	if strings.TrimSpace(workflow.Name) == "" {
		return types.ErrInternal.Wrap("invalid stored workflow name: cannot be empty")
	}
	if err := amount.ValidatePositiveUORCoin("price_uor", workflow.PriceUor); err != nil {
		return types.ErrInternal.Wrapf("invalid stored workflow price_uor: %v", err)
	}
	if workflow.StepCount == 0 {
		return types.ErrInternal.Wrap("invalid stored workflow step_count: must be positive")
	}
	if !registrytypes.IsValidRegistryStatus(workflow.Status) {
		return types.ErrInternal.Wrapf("invalid stored workflow status: %s", workflow.Status)
	}
	return nil
}

func validateTextLength(label string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		return types.ErrInvalidRequest.Wrapf("%s must be valid UTF-8", label)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return types.ErrInvalidRequest.Wrapf("%s cannot be empty", label)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		return types.ErrInvalidRequest.Wrapf("%s length exceeds %d", label, max)
	}
	return nil
}

func validateBytes32Hex(label string, value string) error {
	value = strings.TrimSpace(value)
	if len(value) != 66 || !strings.HasPrefix(value, "0x") {
		return types.ErrInvalidRequest.Wrapf("%s must be a 0x-prefixed bytes32 hex value", label)
	}
	if _, err := hex.DecodeString(value[2:]); err != nil {
		return types.ErrInvalidRequest.Wrapf("%s must be a 0x-prefixed bytes32 hex value", label)
	}
	return nil
}

func validateStoredTextLength(label string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		return types.ErrInternal.Wrapf("invalid stored %s: must be valid UTF-8", label)
	}
	trimmed := strings.TrimSpace(value)
	if value != trimmed {
		// 所有消息写入都会先 TrimSpace；存量字段不规范说明状态绕过了合法写路径。
		return types.ErrInternal.Wrapf("invalid stored %s: must not contain surrounding whitespace", label)
	}
	if required && trimmed == "" {
		return types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	if max > 0 && uint64(utf8.RuneCountInString(trimmed)) > max {
		return types.ErrInternal.Wrapf("invalid stored %s: length exceeds %d", label, max)
	}
	return nil
}

func validateCreateAgentRunMsg(addressCodec address.Codec, params types.Params, msg *types.MsgCreateAgentRun) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if platform.IsConfiguredExecutorAddress(msg.Creator, params.DefaultRunOperator) {
		return types.ErrUnauthorized.Wrap("platform executor cannot create agent run")
	}
	if msg.AgentId == 0 {
		return types.ErrInvalidRequest.Wrap("agent_id must be positive")
	}
	if err := validateBytes32Hex("input_hash", msg.InputHash); err != nil {
		return err
	}
	return validateTextLength("input_uri", msg.InputUri, params.MaxInputUriLength, true)
}

func validateCreateWorkflowRunMsg(addressCodec address.Codec, params types.Params, msg *types.MsgCreateWorkflowRun) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if platform.IsConfiguredExecutorAddress(msg.Creator, params.DefaultRunOperator) {
		return types.ErrUnauthorized.Wrap("platform executor cannot create workflow run")
	}
	if msg.WorkflowId == 0 {
		return types.ErrInvalidRequest.Wrap("workflow_id must be positive")
	}
	if err := validateBytes32Hex("input_hash", msg.InputHash); err != nil {
		return err
	}
	return validateTextLength("input_uri", msg.InputUri, params.MaxInputUriLength, true)
}

func validateOperator(addressCodec address.Codec, params types.Params, operator string) (string, error) {
	canonicalOperator, err := canonicalAddress(addressCodec, "operator", operator)
	if err != nil {
		return "", err
	}
	canonicalDefault, err := canonicalStoredAddress(addressCodec, "default_run_operator", params.DefaultRunOperator)
	if err != nil {
		return "", err
	}
	if canonicalOperator != canonicalDefault {
		return "", types.ErrUnauthorized.Wrap("operator must equal default_run_operator")
	}
	return canonicalOperator, nil
}

func validateStatusUpdateMsg(addressCodec address.Codec, params types.Params, msg *types.MsgUpdateRunStatus) (string, error) {
	if msg == nil {
		return "", types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	canonicalOperator, err := validateOperator(addressCodec, params, msg.Operator)
	if err != nil {
		return "", err
	}
	if msg.RunId == 0 || !types.IsValidRunStatus(msg.Status) {
		return "", types.ErrInvalidRequest.Wrap("run_id or status is invalid")
	}
	return canonicalOperator, nil
}

func validateCompleteResultMsg(addressCodec address.Codec, params types.Params, msg *types.MsgCompleteRunResult) (string, error) {
	if msg == nil {
		return "", types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	canonicalOperator, err := validateOperator(addressCodec, params, msg.Operator)
	if err != nil {
		return "", err
	}
	if msg.RunId == 0 {
		return "", types.ErrInvalidRequest.Wrap("run_id must be positive")
	}
	if err := validateTextLength("result_uri", msg.ResultUri, params.MaxResultUriLength, true); err != nil {
		return "", err
	}
	if err := validateBytes32Hex("result_hash", msg.ResultHash); err != nil {
		return "", err
	}
	return canonicalOperator, nil
}

func validateRecordRunUsageMsg(addressCodec address.Codec, params types.Params, msg *types.MsgRecordRunUsage) (string, error) {
	if msg == nil {
		return "", types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	canonicalOperator, err := validateOperator(addressCodec, params, msg.Operator)
	if err != nil {
		return "", err
	}
	if msg.RunId == 0 {
		return "", types.ErrInvalidRequest.Wrap("run_id must be positive")
	}
	if msg.UsageSequence == 0 {
		return "", types.ErrInvalidRequest.Wrap("usage_sequence must be positive")
	}
	if msg.CumulativeInputTokens == 0 && msg.CumulativeOutputTokens == 0 {
		return "", types.ErrInvalidRequest.Wrap("cumulative token usage must be non-zero")
	}
	if err := validateBytes32Hex("result_hash", msg.ResultHash); err != nil {
		return "", err
	}
	return canonicalOperator, nil
}

func canTransitionRunStatus(from string, to string) bool {
	if from == to {
		return from == types.RunStatusRunning
	}
	switch from {
	case types.RunStatusPending:
		return to == types.RunStatusRunning || to == types.RunStatusFailed
	case types.RunStatusRunning:
		return to == types.RunStatusFailed
	default:
		return false
	}
}
