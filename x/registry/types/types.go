package types

import (
	"fmt"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
)

const (
	// RegistryStatusActive 表示对象可展示且可被运行。
	RegistryStatusActive = "active"
	// RegistryStatusPaused 表示对象可展示但暂不允许新运行。
	RegistryStatusPaused = "paused"
	// RegistryStatusDisabled 表示对象已停用或下架。
	RegistryStatusDisabled = "disabled"

	// AgentBillingModeFixed 表示按次计费；开发阶段要求所有记录显式填写该值。
	AgentBillingModeFixed = "fixed"
	// AgentBillingModeToken 表示按 input/output token 计费，Run 从用户全局授权按累计用量直接扣费。
	AgentBillingModeToken = "token"
)

// IsValidRegistryStatus 校验 Agent / Workflow 共用状态值。
func IsValidRegistryStatus(status string) bool {
	switch status {
	case RegistryStatusActive, RegistryStatusPaused, RegistryStatusDisabled:
		return true
	default:
		return false
	}
}

// NormalizeAgentBillingMode 只移除首尾空白；开发阶段不再把空模式兼容成 fixed。
func NormalizeAgentBillingMode(mode string) string {
	return strings.TrimSpace(mode)
}

// IsTokenBillingAgent 判断 Agent 是否使用 token 计费。
func IsTokenBillingAgent(agent Agent) bool {
	return NormalizeAgentBillingMode(agent.BillingMode) == AgentBillingModeToken
}

// ValidateAgentBilling 校验 Agent 的 OR 计费参数，并要求 billing_mode 显式取 fixed 或 token。
// 所有金额都保留 sdk.Coin 大整数，禁止把 18 位精度 uor 收窄为 uint64。
func ValidateAgentBilling(
	mode string,
	priceUOR sdk.Coin,
	baseUOR sdk.Coin,
	inputRateUOR sdk.Coin,
	outputRateUOR sdk.Coin,
	tokenRateUnit uint64,
) error {
	switch NormalizeAgentBillingMode(mode) {
	case AgentBillingModeFixed:
		if err := amount.ValidatePositiveUORCoin("price_uor", priceUOR); err != nil {
			return err
		}
		for _, field := range []struct {
			label string
			coin  sdk.Coin
		}{
			{label: "base_uor", coin: baseUOR},
			{label: "input_token_rate_uor", coin: inputRateUOR},
			{label: "output_token_rate_uor", coin: outputRateUOR},
		} {
			// 兼容旧 Genesis/测试中 proto3 未设置的 Coin 零值；所有新写入路径会把它规范化为 0uor。
			if field.coin.Denom == "" && (field.coin.Amount.IsNil() || field.coin.Amount.IsZero()) {
				continue
			}
			if err := amount.ValidateNonNegativeUORCoin(field.label, field.coin); err != nil {
				return err
			}
			if !field.coin.IsZero() {
				return fmt.Errorf("fixed %s amount must be zero", field.label)
			}
		}
		if tokenRateUnit != 0 {
			// fixed 模式的唯一价格事实是 price_uor；即使费率 Coin 为零，非零单位也会制造一套看似有效的 token 语义。
			return fmt.Errorf("fixed token_rate_unit must be zero")
		}
		return nil
	case AgentBillingModeToken:
		if err := amount.ValidateNonNegativeUORCoin("price_uor", priceUOR); err != nil {
			return err
		}
		if !priceUOR.IsZero() {
			// token 模式的结算只读取 base/rate 快照；固定价必须严格为零，避免目录展示和 Run 扣费出现双重解释。
			return fmt.Errorf("token price_uor amount must be zero")
		}
		// token 模式允许纯按量计费，因此基础费可以为 0uor；denom、负数和损坏 Coin 仍由统一金额校验拒绝。
		if err := amount.ValidateNonNegativeUORCoin("base_uor", baseUOR); err != nil {
			return fmt.Errorf("token %w", err)
		}
		if err := amount.ValidatePositiveUORCoin("input_token_rate_uor", inputRateUOR); err != nil {
			return fmt.Errorf("token %w", err)
		}
		if err := amount.ValidatePositiveUORCoin("output_token_rate_uor", outputRateUOR); err != nil {
			return fmt.Errorf("token %w", err)
		}
		if tokenRateUnit == 0 {
			return fmt.Errorf("token_rate_unit must be positive")
		}
		return nil
	default:
		return fmt.Errorf("billing_mode must be fixed or token")
	}
}
