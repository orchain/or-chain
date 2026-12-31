package types_test

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
)

// testUOR 让 Registry Genesis 测试用与生产一致的 sdk.Coin 表达价格和 token 费率。
func testUOR(value any) sdk.Coin {
	integer, ok := sdkmath.NewIntFromString(fmt.Sprint(value))
	if !ok {
		panic(fmt.Sprintf("invalid test uor amount %v", value))
	}
	return sdk.NewCoin(amount.BaseDenom, integer)
}
