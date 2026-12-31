package types_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/registry/types"
)

func TestDefaultParamsMatchRequirements(t *testing.T) {
	params := types.DefaultParams()

	// 协议规定了 Registry 字段长度，默认 Genesis 必须直接使用这些值。
	require.Equal(t, uint64(64), params.MaxAgentNameLength)
	require.Equal(t, uint64(512), params.MaxAgentSummaryLength)
	require.Equal(t, uint64(64), params.MaxWorkflowNameLength)
	require.Equal(t, uint64(512), params.MaxWorkflowSummaryLength)
	// agent_type 参与目录筛选，URI 会进入链状态、JSON 查询和前端链接；
	// 三者必须有明确默认上限，不能再依赖调用方自觉控制输入大小。
	require.Equal(t, uint64(64), params.MaxAgentTypeLength)
	require.Equal(t, uint64(2048), params.MaxCoverUriLength)
	require.Equal(t, uint64(2048), params.MaxMetadataUriLength)
	require.NoError(t, params.Validate())
}

func TestParamsValidateRejectsInvalidExtendedRegistryLimits(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*types.Params)
	}{
		{
			name: "agent_type 长度为零",
			mutate: func(params *types.Params) {
				params.MaxAgentTypeLength = 0
			},
		},
		{
			name: "agent_type 超过治理安全上限",
			mutate: func(params *types.Params) {
				params.MaxAgentTypeLength = 257
			},
		},
		{
			name: "cover_uri 长度为零",
			mutate: func(params *types.Params) {
				params.MaxCoverUriLength = 0
			},
		},
		{
			name: "cover_uri 超过治理安全上限",
			mutate: func(params *types.Params) {
				params.MaxCoverUriLength = 8193
			},
		},
		{
			name: "metadata_uri 长度为零",
			mutate: func(params *types.Params) {
				params.MaxMetadataUriLength = 0
			},
		},
		{
			name: "metadata_uri 超过治理安全上限",
			mutate: func(params *types.Params) {
				params.MaxMetadataUriLength = 8193
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			params := types.DefaultParams()
			testCase.mutate(&params)

			// 治理可以在合理区间内调整限制，但不能把限制关闭或调到足以放大区块状态的值。
			require.Error(t, params.Validate())
		})
	}
}

func TestParamsValidateAcceptsExtendedRegistryGovernanceCaps(t *testing.T) {
	params := types.DefaultParams()
	params.MaxAgentTypeLength = 256
	params.MaxCoverUriLength = 8192
	params.MaxMetadataUriLength = 8192

	// 上限本身是合法边界，避免实现把“超过上限”误写成“达到上限”。
	require.NoError(t, params.Validate())
}
