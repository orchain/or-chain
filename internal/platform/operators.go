package platform

import (
	"fmt"
	"strings"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/ethereum/go-ethereum/common"
)

const originsAccountPrefix = "origins"

// NormalizeOriginsAccountAddress 把部署者提供的 Origins Bech32 或 EVM 十六进制地址
// 规范成唯一的小写 origins 地址。初始化入口必须共享这一实现，避免 Docker 与 CLI
// 分别接受不同的地址长度、HRP 或零地址，最终生成无法由私钥控制的 Operator。
func NormalizeOriginsAccountAddress(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("account address must not be empty")
	}

	var payload []byte
	if strings.HasPrefix(value, "0x") || strings.HasPrefix(value, "0X") {
		if !common.IsHexAddress(value) {
			return "", fmt.Errorf("invalid EVM account address")
		}
		payload = common.HexToAddress(value).Bytes()
	} else {
		hrp, decoded, err := bech32.DecodeAndConvert(value)
		if err != nil {
			return "", fmt.Errorf("invalid bech32 account address: %w", err)
		}
		if !strings.EqualFold(hrp, originsAccountPrefix) {
			return "", fmt.Errorf("account address prefix must be %s, got %q", originsAccountPrefix, hrp)
		}
		payload = decoded
	}

	if len(payload) != common.AddressLength {
		return "", fmt.Errorf("account address must contain %d bytes, got %d", common.AddressLength, len(payload))
	}
	if common.BytesToAddress(payload) == (common.Address{}) {
		// 零地址没有对应私钥；把它写入 Genesis 会让执行事实无法正常回写，只能再通过治理修复。
		return "", fmt.Errorf("account address must not be the zero address")
	}

	normalized, err := bech32.ConvertAndEncode(originsAccountPrefix, payload)
	if err != nil {
		return "", fmt.Errorf("normalize account address: %w", err)
	}
	return normalized, nil
}

// IsConfiguredExecutorAddress 只识别调用方从当前链 Params 明确传入的 Operator。
// 治理轮换后旧地址必须立即失去执行器身份，因此这里不能保留任何历史地址或源码后备值。
func IsConfiguredExecutorAddress(address string, configuredOperators ...string) bool {
	normalized := strings.TrimSpace(address)
	if normalized == "" {
		return false
	}
	for _, operator := range configuredOperators {
		configured := strings.TrimSpace(operator)
		if configured != "" && strings.EqualFold(normalized, configured) {
			// Bech32 允许整串大写或小写；二者承载相同账户 bytes，权限比较必须视为同一地址。
			return true
		}
	}
	return false
}
