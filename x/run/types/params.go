package types

import (
	"bytes"
	"fmt"
	"math"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"

	"orchain/internal/chainprofile"
)

const evmAccountAddressLength = 20

// DefaultMaxInputURILength 是协议规定的输入 URI 最大长度。
var DefaultMaxInputURILength uint64 = 512

// DefaultMaxResultURILength 是协议规定的结果 URI 最大长度。
var DefaultMaxResultURILength uint64 = 512

// DefaultRunTimeoutSeconds 是协议规定的 Run 默认超时自然时间，单位为秒。
// 18,000 秒等于 5 小时，不依赖实际区块产出速度。
var DefaultRunTimeoutSeconds uint64 = chainprofile.TargetRunTimeoutSeconds

// NewParams 创建新的 Params 实例。
func NewParams(
	maxInputURILength uint64,
	maxResultURILength uint64,
	runTimeoutSeconds uint64,
	defaultRunOperator string,
) Params {
	return Params{
		MaxInputUriLength:  maxInputURILength,
		MaxResultUriLength: maxResultURILength,
		RunTimeoutSeconds:  runTimeoutSeconds,
		DefaultRunOperator: defaultRunOperator,
	}
}

// DefaultParams 返回等待新链初始化入口补全的中性参数模板。
// Operator 故意保持为空，避免任何账户地址被编译进链二进制；部署流程必须显式注入后再执行 Genesis 校验。
func DefaultParams() Params {
	return NewParams(
		DefaultMaxInputURILength,
		DefaultMaxResultURILength,
		DefaultRunTimeoutSeconds,
		"",
	)
}

// Validate 校验模块参数集合。
func (p Params) Validate() error {
	if err := validateMaxInputURILength(p.MaxInputUriLength); err != nil {
		return err
	}

	if err := validateMaxResultURILength(p.MaxResultUriLength); err != nil {
		return err
	}

	if err := validateRunTimeoutSeconds(p.RunTimeoutSeconds); err != nil {
		return err
	}

	if err := validateDefaultRunOperator(p.DefaultRunOperator); err != nil {
		return err
	}

	return nil
}

// validateMaxInputURILength 校验 MaxInputUriLength 参数。
func validateMaxInputURILength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_input_uri_length must be positive")
	}
	return nil
}

// validateMaxResultURILength 校验 MaxResultUriLength 参数。
func validateMaxResultURILength(v uint64) error {
	if v == 0 {
		return fmt.Errorf("max_result_uri_length must be positive")
	}
	return nil
}

// validateRunTimeoutSeconds 校验 RunTimeoutSeconds 参数。
func validateRunTimeoutSeconds(v uint64) error {
	if v == 0 {
		return fmt.Errorf("run_timeout_seconds must be positive")
	}
	if v > math.MaxInt64 {
		// 链上 Unix 时间采用 int64；超过其正数范围的秒数无法安全加到创建时间上，会造成时间溢出。
		return fmt.Errorf("run_timeout_seconds must not exceed %d", int64(math.MaxInt64))
	}
	return nil
}

// validateDefaultRunOperator 校验 DefaultRunOperator 参数。
func validateDefaultRunOperator(v string) error {
	if v == "" {
		return fmt.Errorf("default_run_operator must not be empty")
	}

	operatorBytes, err := addresscodec.NewBech32Codec("origins").StringToBytes(v)
	if err != nil {
		return fmt.Errorf("default_run_operator must be a valid origins address: %w", err)
	}
	if len(operatorBytes) != evmAccountAddressLength {
		// default_run_operator 由 EVM msg.sender 驱动，非 20 字节地址会让所有 Run precompile 回写永久失去授权主体。
		return fmt.Errorf("default_run_operator must decode to %d bytes", evmAccountAddressLength)
	}
	if bytes.Equal(operatorBytes, make([]byte, evmAccountAddressLength)) {
		// 全零地址没有可签名私钥；若把它设为默认执行器，正常原生交易和 EVM 调用都无法完成 Run 状态回写，
		// 连 BeginBlock 超时失败处理复用的 MsgServer 也会绑定到一个不可控制的授权主体。
		return fmt.Errorf("default_run_operator must not be the zero address")
	}

	return nil
}
