package types

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"orchain/internal/amount"
)

// DefaultGenesis 返回默认 genesis state。
// 默认 genesis 只初始化模块参数和自增 ID，不再预置 Agent/Workflow 样例。
// 这样 API 在全新链上只会返回真实交易创建的数据，避免前端看起来一直停留在预览样例。
func DefaultGenesis() *GenesisState {
	return &GenesisState{
		Params:         DefaultParams(),
		Agents:         []Agent{},
		Workflows:      []Workflow{},
		NextAgentId:    1,
		NextWorkflowId: 1,
	}
}

// Validate 执行基础 genesis state 校验，发现任何失败都会返回错误。
// 注意这里不校验 bech32 地址格式，地址格式由 keeper.InitGenesis 使用应用 addressCodec 再校验。
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}

	seenAgents := make(map[uint64]struct{}, len(gs.Agents))
	var maxAgentID uint64
	for _, agent := range gs.Agents {
		if agent.AgentId == 0 {
			return fmt.Errorf("agent_id must be positive")
		}
		if _, ok := seenAgents[agent.AgentId]; ok {
			return fmt.Errorf("duplicated agent_id %d", agent.AgentId)
		}
		seenAgents[agent.AgentId] = struct{}{}
		if agent.AgentId > maxAgentID {
			maxAgentID = agent.AgentId
		}
		if strings.TrimSpace(agent.Owner) == "" {
			// owner 运行时固定来自 creator；空 owner 会让后续 UpdateAgent 无法进行权限判断。
			return fmt.Errorf("agent %d owner cannot be empty", agent.AgentId)
		}
		if err := validateGenesisTextLength("agent", agent.AgentId, "name", agent.Name, gs.Params.MaxAgentNameLength, true); err != nil {
			return err
		}
		if err := validateGenesisTextLength("agent", agent.AgentId, "summary", agent.Summary, gs.Params.MaxAgentSummaryLength, false); err != nil {
			return err
		}
		if err := validateGenesisTextLength("agent", agent.AgentId, "agent_type", agent.AgentType, 0, true); err != nil {
			// agent_type 是 Agent 目录分类字段，genesis 导入必须与 RegisterAgent 保持同样的必填约束。
			return err
		}
		if err := validateGenesisTextLength("agent", agent.AgentId, "cover_uri", agent.CoverUri, 0, false); err != nil {
			return err
		}
		if err := validateGenesisTextLength("agent", agent.AgentId, "metadata_uri", agent.MetadataUri, 0, false); err != nil {
			return err
		}
		if err := ValidateAgentBilling(agent.BillingMode, agent.PriceUor, agent.BaseUor, agent.InputTokenRateUor, agent.OutputTokenRateUor, agent.TokenRateUnit); err != nil {
			return fmt.Errorf("agent %d invalid billing: %w", agent.AgentId, err)
		}
		if agent.CreatedAt < 0 || agent.UpdatedAt < agent.CreatedAt {
			// Agent 用时间字段做审计和版本刷新，Genesis 不能导入负时间或时间倒退记录。
			return fmt.Errorf("agent %d timestamps are invalid: created_at must be non-negative and updated_at must not precede it", agent.AgentId)
		}
		if !IsValidRegistryStatus(agent.Status) {
			return fmt.Errorf("agent %d status is invalid", agent.AgentId)
		}
	}
	if gs.NextAgentId == 0 {
		return fmt.Errorf("next_agent_id must be positive")
	}
	if gs.NextAgentId == math.MaxUint64 {
		return fmt.Errorf("next_agent_id overflow")
	}
	if gs.NextAgentId <= maxAgentID {
		return fmt.Errorf("next_agent_id must be greater than existing max agent id %d", maxAgentID)
	}

	seenWorkflows := make(map[uint64]struct{}, len(gs.Workflows))
	var maxWorkflowID uint64
	for _, workflow := range gs.Workflows {
		if workflow.WorkflowId == 0 {
			return fmt.Errorf("workflow_id must be positive")
		}
		if _, ok := seenWorkflows[workflow.WorkflowId]; ok {
			return fmt.Errorf("duplicated workflow_id %d", workflow.WorkflowId)
		}
		seenWorkflows[workflow.WorkflowId] = struct{}{}
		if workflow.WorkflowId > maxWorkflowID {
			maxWorkflowID = workflow.WorkflowId
		}
		if strings.TrimSpace(workflow.Owner) == "" {
			// Workflow owner 同样是权限锚点，genesis 不能导入没有 owner 的目录项。
			return fmt.Errorf("workflow %d owner cannot be empty", workflow.WorkflowId)
		}
		if err := validateGenesisTextLength("workflow", workflow.WorkflowId, "name", workflow.Name, gs.Params.MaxWorkflowNameLength, true); err != nil {
			return err
		}
		if err := validateGenesisTextLength("workflow", workflow.WorkflowId, "summary", workflow.Summary, gs.Params.MaxWorkflowSummaryLength, false); err != nil {
			return err
		}
		if err := validateGenesisTextLength("workflow", workflow.WorkflowId, "metadata_uri", workflow.MetadataUri, 0, false); err != nil {
			return err
		}
		if err := amount.ValidatePositiveUORCoin("price_uor", workflow.PriceUor); err != nil {
			return fmt.Errorf("workflow %d invalid price_uor: %w", workflow.WorkflowId, err)
		}
		if workflow.StepCount == 0 {
			return fmt.Errorf("workflow %d step_count must be positive", workflow.WorkflowId)
		}
		if workflow.CreatedAt < 0 || workflow.UpdatedAt < workflow.CreatedAt {
			// Workflow 与 Agent 共用单调审计时间不变量，保证导出/重启后排序语义不变。
			return fmt.Errorf("workflow %d timestamps are invalid: created_at must be non-negative and updated_at must not precede it", workflow.WorkflowId)
		}
		if !IsValidRegistryStatus(workflow.Status) {
			return fmt.Errorf("workflow %d status is invalid", workflow.WorkflowId)
		}
	}
	if gs.NextWorkflowId == 0 {
		return fmt.Errorf("next_workflow_id must be positive")
	}
	if gs.NextWorkflowId == math.MaxUint64 {
		return fmt.Errorf("next_workflow_id overflow")
	}
	if gs.NextWorkflowId <= maxWorkflowID {
		return fmt.Errorf("next_workflow_id must be greater than existing max workflow id %d", maxWorkflowID)
	}

	return nil
}

func validateGenesisTextLength(entity string, id uint64, field string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		// Genesis JSON 必须能无损往返；非法 UTF-8 会被编码器替换，导致导入值与导出值不同。
		return fmt.Errorf("%s %d %s must be valid UTF-8", entity, id, field)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return fmt.Errorf("%s %d %s cannot be empty", entity, id, field)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		// 运行时 Msg 校验按 rune 数限制用户可见文本，genesis 导入也使用同一口径，
		// 避免中文等多字节字符被字节长度误伤，同时阻止手工 genesis 绕过参数上限。
		return fmt.Errorf("%s %d %s length exceeds %d", entity, id, field, max)
	}
	return nil
}
