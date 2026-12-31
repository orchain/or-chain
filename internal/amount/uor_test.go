package amount

import (
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestValidatePositiveUORCoinAcceptsAmountsAboveUint64(t *testing.T) {
	// OR 使用 18 位精度，业务金额不能受 uint64 上限约束；
	// 这里用 2^80 验证公共金额校验始终保留 Cosmos SDK 大整数语义。
	hugeAmount := sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 80))
	require.NoError(t, ValidatePositiveUORCoin("price_uor", sdk.NewCoin(BaseDenom, hugeAmount)))
}

func TestValidatePositiveUORCoinRejectsInvalidDenomAndAmount(t *testing.T) {
	testCases := []struct {
		name string
		coin sdk.Coin
		want string
	}{
		{name: "wrong denom", coin: sdk.NewInt64Coin("uatom", 1), want: BaseDenom},
		{name: "zero", coin: sdk.NewInt64Coin(BaseDenom, 0), want: "positive"},
		{name: "negative", coin: sdk.Coin{Denom: BaseDenom, Amount: sdkmath.NewInt(-1)}, want: "valid"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePositiveUORCoin("price_uor", tc.coin)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestZeroUORCoinUsesCanonicalDenom(t *testing.T) {
	require.Equal(t, sdk.NewInt64Coin(BaseDenom, 0), ZeroUORCoin())
}
