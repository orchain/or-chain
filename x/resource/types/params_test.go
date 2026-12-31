package types_test

import (
	"fmt"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/x/resource/types"
)

func TestDefaultParamsRequireDeploymentOperatorInjection(t *testing.T) {
	params := types.DefaultParams()

	// Resource 数值限制仍有安全默认值，但 Operator 必须由新链部署配置提供。
	require.Equal(t, uint64(86400), params.ActivationTimeoutSeconds)
	require.Equal(t, uint32(12), params.MaxMonthPeriodCount)
	require.Equal(t, uint32(3), params.MaxYearPeriodCount)
	require.Equal(t, uint64(64), params.MaxResourceNameLength)
	require.Equal(t, uint64(32), params.MaxRegionLength)
	require.Empty(t, params.DefaultResourceOperator)
	require.ErrorContains(t, params.Validate(), "default_resource_operator must not be empty")

	params.DefaultResourceOperator = resourceParamsTestAddress(t, 0x72)
	require.NoError(t, params.Validate())
}

func resourceParamsTestAddress(t *testing.T, seed byte) string {
	t.Helper()
	payload := make([]byte, 20)
	for index := range payload {
		payload[index] = seed
	}
	address, err := sdk.Bech32ifyAddressBytes("origins", payload)
	require.NoError(t, err)
	return address
}

func TestParamsValidateRejectsZeroLeasePackageLimits(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*types.Params)
	}{
		{
			name: "activation timeout",
			mutate: func(params *types.Params) {
				params.ActivationTimeoutSeconds = 0
			},
		},
		{
			name: "month period count",
			mutate: func(params *types.Params) {
				params.MaxMonthPeriodCount = 0
			},
		},
		{
			name: "year period count",
			mutate: func(params *types.Params) {
				params.MaxYearPeriodCount = 0
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := types.DefaultParams()
			test.mutate(&params)

			// 零值会让所有对应套餐无法创建或让 created 租约立即超时，
			// 治理参数写入和 Genesis 导入必须在进入状态机前拒绝。
			require.Error(t, params.Validate())
		})
	}
}

func TestParamsValidateRejectsInvalidDefaultResourceOperator(t *testing.T) {
	params := types.DefaultParams()
	params.DefaultResourceOperator = "not-an-origins-address"

	require.Error(t, params.Validate())
}

func TestParamsValidateRejectsNonEVMDefaultResourceOperatorLengths(t *testing.T) {
	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d_bytes", length), func(t *testing.T) {
			operatorBytes := make([]byte, length)
			for i := range operatorBytes {
				operatorBytes[i] = byte(i + 1)
			}
			operator, err := sdk.Bech32ifyAddressBytes("origins", operatorBytes)
			require.NoError(t, err)

			params := types.DefaultParams()
			params.DefaultResourceOperator = operator

			// 该地址通过 origins Bech32 解码，但无法无损写入预编译事件固定的 20 字节 EVM address。
			require.ErrorContains(t, params.Validate(), "20 bytes")
		})
	}
}

func TestParamsValidateRejectsZeroDefaultResourceOperator(t *testing.T) {
	zeroOperator, err := sdk.Bech32ifyAddressBytes("origins", make([]byte, 20))
	require.NoError(t, err)
	params := types.DefaultParams()
	params.DefaultResourceOperator = zeroOperator

	// 全零 20 字节能通过 Bech32 和 EVM 长度校验，但没有可用私钥，
	// 一旦成为默认执行器，所有 created 租约都无法由合法调用者推进状态。
	require.ErrorContains(t, params.Validate(), "zero address")
}
