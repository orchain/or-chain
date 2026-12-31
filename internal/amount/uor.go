// Package amount 集中定义 Origins 原生 OR 资产的链上金额口径。
// 业务模块统一复用这里的 denom 与校验，避免 Registry、Run、Resource 各自维护不同精度或错误文案。
package amount

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// BaseDenom 是 OR 在 Cosmos SDK 状态、交易和 Gas 中使用的唯一最小单位。
	BaseDenom = "uor"
	// DisplayDenom 是 Bank Metadata 使用的合法展示 denom；钱包对外符号仍为 OR。
	DisplayDenom = "orx"
)

// ZeroUORCoin 返回带有规范 denom 的零金额。
// 使用显式 uor 零值可以让 Run 的未结算字段在 Genesis、查询和不变量比较中保持同一类型。
func ZeroUORCoin() sdk.Coin {
	return sdk.NewInt64Coin(BaseDenom, 0)
}

// ValidatePositiveUORCoin 校验业务价格或托管金额必须是合法的正数 uor。
// sdk.Coin 内部使用任意精度整数，因此这里禁止转换为 uint64，避免 18 位精度的大额 OR 被截断。
func ValidatePositiveUORCoin(label string, coin sdk.Coin) error {
	if !coin.IsValid() {
		return fmt.Errorf("%s must be a valid coin", label)
	}
	if coin.Denom != BaseDenom {
		return fmt.Errorf("%s denom must be %s", label, BaseDenom)
	}
	if !coin.Amount.IsPositive() {
		return fmt.Errorf("%s amount must be positive", label)
	}
	return nil
}

// ValidateNonNegativeUORCoin 校验 Run 账务字段允许为零但不能为负数或其他 denom。
func ValidateNonNegativeUORCoin(label string, coin sdk.Coin) error {
	if !coin.IsValid() {
		return fmt.Errorf("%s must be a valid coin", label)
	}
	if coin.Denom != BaseDenom {
		return fmt.Errorf("%s denom must be %s", label, BaseDenom)
	}
	if coin.Amount.IsNegative() {
		return fmt.Errorf("%s amount must not be negative", label)
	}
	return nil
}
