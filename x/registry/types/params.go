package types

import "fmt"

// DefaultMaxAgentNameLength 是协议规定的 Agent 名称最大长度。
var DefaultMaxAgentNameLength uint64 = 64

// DefaultMaxAgentSummaryLength 是协议规定的 Agent 简述最大长度。
var DefaultMaxAgentSummaryLength uint64 = 512

// DefaultMaxWorkflowNameLength 是协议规定的 Workflow 名称最大长度。
var DefaultMaxWorkflowNameLength uint64 = 64

// DefaultMaxWorkflowSummaryLength 是协议规定的 Workflow 简述最大长度。
var DefaultMaxWorkflowSummaryLength uint64 = 512

// DefaultMaxAgentTypeLength 是 Agent 分类字段的默认最大 Unicode 字符数。
var DefaultMaxAgentTypeLength uint64 = 64

// DefaultMaxCoverURILength 是 Agent 封面 URI 的默认最大 Unicode 字符数。
var DefaultMaxCoverURILength uint64 = 2048

// DefaultMaxMetadataURILength 是 Agent 与 Workflow 元数据 URI 的默认最大 Unicode 字符数。
var DefaultMaxMetadataURILength uint64 = 2048

const (
	// maxGovernanceAgentTypeLength 防止治理把短分类字段扩成可大量占用共识状态的任意文本。
	maxGovernanceAgentTypeLength uint64 = 256
	// maxGovernanceRegistryURILength 允许常见 URL、IPFS 与 data-free 元数据定位符，同时限制单记录状态膨胀。
	maxGovernanceRegistryURILength uint64 = 8192
)

// NewParams 创建新的 Params 实例。
func NewParams(
	maxAgentNameLength uint64,
	maxAgentSummaryLength uint64,
	maxWorkflowNameLength uint64,
	maxWorkflowSummaryLength uint64,
	maxAgentTypeLength uint64,
	maxCoverURILength uint64,
	maxMetadataURILength uint64,
) Params {
	return Params{
		MaxAgentNameLength:       maxAgentNameLength,
		MaxAgentSummaryLength:    maxAgentSummaryLength,
		MaxWorkflowNameLength:    maxWorkflowNameLength,
		MaxWorkflowSummaryLength: maxWorkflowSummaryLength,
		MaxAgentTypeLength:       maxAgentTypeLength,
		MaxCoverUriLength:        maxCoverURILength,
		MaxMetadataUriLength:     maxMetadataURILength,
	}
}

// DefaultParams 返回默认模块参数。
// 这些参数只控制链上字段长度，不控制前端展示样式。
func DefaultParams() Params {
	return NewParams(
		DefaultMaxAgentNameLength,
		DefaultMaxAgentSummaryLength,
		DefaultMaxWorkflowNameLength,
		DefaultMaxWorkflowSummaryLength,
		DefaultMaxAgentTypeLength,
		DefaultMaxCoverURILength,
		DefaultMaxMetadataURILength,
	)
}

// Validate 校验模块参数集合。
func (p Params) Validate() error {
	if err := validateMaxAgentNameLength(p.MaxAgentNameLength); err != nil {
		return err
	}

	if err := validateMaxAgentSummaryLength(p.MaxAgentSummaryLength); err != nil {
		return err
	}

	if err := validateMaxWorkflowNameLength(p.MaxWorkflowNameLength); err != nil {
		return err
	}

	if err := validateMaxWorkflowSummaryLength(p.MaxWorkflowSummaryLength); err != nil {
		return err
	}

	if err := validateBoundedPositiveLength(
		"max_agent_type_length",
		p.MaxAgentTypeLength,
		maxGovernanceAgentTypeLength,
	); err != nil {
		return err
	}

	if err := validateBoundedPositiveLength(
		"max_cover_uri_length",
		p.MaxCoverUriLength,
		maxGovernanceRegistryURILength,
	); err != nil {
		return err
	}

	if err := validateBoundedPositiveLength(
		"max_metadata_uri_length",
		p.MaxMetadataUriLength,
		maxGovernanceRegistryURILength,
	); err != nil {
		return err
	}

	return nil
}

// validateBoundedPositiveLength 同时约束参数的下界和治理安全上界。
// 旧版四个字段只要求正数；新增字段直接限制最大可写状态，必须避免治理把上限调成 uint64 极值。
func validateBoundedPositiveLength(label string, value uint64, maximum uint64) error {
	if value == 0 {
		return fmt.Errorf("%s must be positive", label)
	}
	if value > maximum {
		return fmt.Errorf("%s must not exceed %d", label, maximum)
	}
	return nil
}

// validateMaxAgentNameLength 校验 MaxAgentNameLength 参数。
func validateMaxAgentNameLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_agent_name_length must be positive")
	}
	return nil
}

// validateMaxAgentSummaryLength 校验 MaxAgentSummaryLength 参数。
func validateMaxAgentSummaryLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_agent_summary_length must be positive")
	}
	return nil
}

// validateMaxWorkflowNameLength 校验 MaxWorkflowNameLength 参数。
func validateMaxWorkflowNameLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_workflow_name_length must be positive")
	}
	return nil
}

// validateMaxWorkflowSummaryLength 校验 MaxWorkflowSummaryLength 参数。
func validateMaxWorkflowSummaryLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_workflow_summary_length must be positive")
	}
	return nil
}
