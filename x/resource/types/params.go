package types

import (
	"fmt"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/ethereum/go-ethereum/common"
)

// DefaultMaxResourceNameLength 是协议规定的资源名称最大长度。
var DefaultMaxResourceNameLength uint64 = 64

// DefaultMaxRegionLength 是协议规定的地域字段最大长度。
var DefaultMaxRegionLength uint64 = 32

// DefaultActivationTimeoutSeconds 是 created Lease 等待服务器开通的默认最长时间。
var DefaultActivationTimeoutSeconds uint64 = 24 * 60 * 60

// DefaultMaxMonthPeriodCount 是单笔包月 Lease 默认允许的最大周期数量。
var DefaultMaxMonthPeriodCount uint32 = 12

// DefaultMaxYearPeriodCount 是单笔包年 Lease 默认允许的最大周期数量。
var DefaultMaxYearPeriodCount uint32 = 3

// NewParams 创建新的 Params 实例。
func NewParams(
	maxResourceNameLength uint64,
	maxRegionLength uint64,
	defaultResourceOperator string,
	activationTimeoutSeconds uint64,
	maxMonthPeriodCount uint32,
	maxYearPeriodCount uint32,
) Params {
	return Params{
		MaxResourceNameLength:    maxResourceNameLength,
		MaxRegionLength:          maxRegionLength,
		DefaultResourceOperator:  defaultResourceOperator,
		ActivationTimeoutSeconds: activationTimeoutSeconds,
		MaxMonthPeriodCount:      maxMonthPeriodCount,
		MaxYearPeriodCount:       maxYearPeriodCount,
	}
}

// DefaultParams 返回等待新链初始化入口补全的中性参数模板。
// Operator 故意为空，防止部署身份固化进二进制；初始化脚本必须显式设置并通过严格 Params 校验。
func DefaultParams() Params {
	return NewParams(
		DefaultMaxResourceNameLength,
		DefaultMaxRegionLength,
		"",
		DefaultActivationTimeoutSeconds,
		DefaultMaxMonthPeriodCount,
		DefaultMaxYearPeriodCount,
	)
}

// Validate 校验模块参数集合。
func (p Params) Validate() error {
	if err := validateMaxResourceNameLength(p.MaxResourceNameLength); err != nil {
		return err
	}

	if err := validateMaxRegionLength(p.MaxRegionLength); err != nil {
		return err
	}

	if err := validateDefaultResourceOperator(p.DefaultResourceOperator); err != nil {
		return err
	}

	if err := validateActivationTimeoutSeconds(p.ActivationTimeoutSeconds); err != nil {
		return err
	}

	if err := validateMaxMonthPeriodCount(p.MaxMonthPeriodCount); err != nil {
		return err
	}

	if err := validateMaxYearPeriodCount(p.MaxYearPeriodCount); err != nil {
		return err
	}

	return nil
}

// validateMaxResourceNameLength 校验 MaxResourceNameLength 参数。
func validateMaxResourceNameLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_resource_name_length must be positive")
	}
	return nil
}

// validateMaxRegionLength 校验 MaxRegionLength 参数。
func validateMaxRegionLength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_region_length must be positive")
	}
	return nil
}

// validateActivationTimeoutSeconds 校验 created Lease 的激活超时秒数。
func validateActivationTimeoutSeconds(v uint64) error {
	if v == 0 {
		return fmt.Errorf("activation_timeout_seconds must be positive")
	}
	return nil
}

// validateMaxMonthPeriodCount 校验单笔包月套餐周期上限。
func validateMaxMonthPeriodCount(v uint32) error {
	if v == 0 {
		return fmt.Errorf("max_month_period_count must be positive")
	}
	return nil
}

// validateMaxYearPeriodCount 校验单笔包年套餐周期上限。
func validateMaxYearPeriodCount(v uint32) error {
	if v == 0 {
		return fmt.Errorf("max_year_period_count must be positive")
	}
	return nil
}

// validateDefaultResourceOperator 校验 DefaultResourceOperator 参数。
func validateDefaultResourceOperator(v string) error {
	if v == "" {
		return fmt.Errorf("default_resource_operator must not be empty")
	}

	operatorBytes, err := addresscodec.NewBech32Codec("origins").StringToBytes(v)
	if err != nil {
		return fmt.Errorf("default_resource_operator must be a valid origins address: %w", err)
	}
	if len(operatorBytes) != common.AddressLength {
		// 默认资源执行器会作为 EVM 预编译调用者和事件 address；Bech32 格式合法但非 20 字节仍会导致截断或补零。
		return fmt.Errorf("default_resource_operator must decode to %d bytes", common.AddressLength)
	}
	if common.BytesToAddress(operatorBytes) == (common.Address{}) {
		// 零地址虽然能编码为合法 origins Bech32，但没有可持有的私钥；
		// 若允许写入 Params，created 租约将永久无法由默认执行器推进到 active/cancelled/expired。
		return fmt.Errorf("default_resource_operator must not be the zero address")
	}

	return nil
}
