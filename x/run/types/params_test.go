package types_test

import (
	"math"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/x/run/types"
)

func TestDefaultParamsRequireDeploymentOperatorInjection(t *testing.T) {
	params := types.DefaultParams()

	// 中性模板只提供数值默认值；Operator 必须由创建新链的初始化入口显式注入。
	require.Equal(t, uint64(512), params.MaxInputUriLength)
	require.Equal(t, uint64(512), params.MaxResultUriLength)
	require.Equal(t, uint64(18000), params.RunTimeoutSeconds)
	require.Empty(t, params.DefaultRunOperator)
	require.ErrorContains(t, params.Validate(), "default_run_operator must not be empty")

	params.DefaultRunOperator = runParamsTestAddress(t, 0x71)
	require.NoError(t, params.Validate())
}

func runParamsTestAddress(t *testing.T, seed byte) string {
	t.Helper()
	payload := make([]byte, 20)
	for index := range payload {
		payload[index] = seed
	}
	address, err := sdk.Bech32ifyAddressBytes("origins", payload)
	require.NoError(t, err)
	return address
}

func TestParamsValidateRejectsInvalidDefaultRunOperator(t *testing.T) {
	params := types.DefaultParams()
	params.DefaultRunOperator = "not-an-origins-address"

	require.Error(t, params.Validate())
}

func TestParamsRejectsOperatorWithoutEVMCompatibleAddressLength(t *testing.T) {
	operatorBytes := make([]byte, 32)
	for i := range operatorBytes {
		operatorBytes[i] = 1
	}
	operator, err := sdk.Bech32ifyAddressBytes("origins", operatorBytes)
	require.NoError(t, err)
	params := types.DefaultParams()
	params.DefaultRunOperator = operator

	// Run operator 必须能与 EVM msg.sender 一一映射；32 字节模块地址不能被静默配置成 precompile operator。
	require.Error(t, params.Validate())
}

func TestParamsRejectsZeroDefaultRunOperator(t *testing.T) {
	zeroOperator, err := sdk.Bech32ifyAddressBytes("origins", make([]byte, 20))
	require.NoError(t, err)
	params := types.DefaultParams()
	params.DefaultRunOperator = zeroOperator

	// 零地址虽然能编码成 20 字节 Bech32，但没有可用私钥，配置后所有 Run 状态回写和超时失败处理都会永久失去授权执行者。
	require.ErrorContains(t, params.Validate(), "must not be the zero address")
}

func TestParamsRejectsTimeoutBeyondUnixTimeRange(t *testing.T) {
	params := types.DefaultParams()
	params.RunTimeoutSeconds = uint64(math.MaxInt64) + 1

	// 链上 Unix 秒使用 int64；超过该范围无法与 created_at 安全相加，必须在参数更新时拒绝。
	require.ErrorContains(t, params.Validate(), "run_timeout_seconds must not exceed")
}
