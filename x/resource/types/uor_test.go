package types_test

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
)

// testUOR 让 Resource Genesis 测试直接覆盖 sdk.Coin 的 denom 与任意精度金额。
func testUOR(value any) sdk.Coin {
	integer, ok := sdkmath.NewIntFromString(fmt.Sprint(value))
	if !ok {
		panic(fmt.Sprintf("invalid test uor amount %v", value))
	}
	return sdk.NewCoin(amount.BaseDenom, integer)
}
