package keeper_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/registry/types"
)

func TestMigrate2To3BackfillsExtendedRegistryLimits(t *testing.T) {
	f := initFixture(t)
	legacyParams := types.DefaultParams()
	legacyParams.MaxAgentNameLength = 48
	legacyParams.MaxAgentSummaryLength = 320
	legacyParams.MaxWorkflowNameLength = 40
	legacyParams.MaxWorkflowSummaryLength = 400
	// v2 protobuf 不包含以下三个字段，使用新结构解码旧字节时会得到零值。
	legacyParams.MaxAgentTypeLength = 0
	legacyParams.MaxCoverUriLength = 0
	legacyParams.MaxMetadataUriLength = 0
	require.NoError(t, f.keeper.Params.Set(f.ctx, legacyParams))

	err := f.keeper.Migrate2To3(f.ctx)

	require.NoError(t, err)
	migrated, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	// 迁移只补新字段，治理在 v2 已设置的四个旧限制必须原样保留。
	require.Equal(t, uint64(48), migrated.MaxAgentNameLength)
	require.Equal(t, uint64(320), migrated.MaxAgentSummaryLength)
	require.Equal(t, uint64(40), migrated.MaxWorkflowNameLength)
	require.Equal(t, uint64(400), migrated.MaxWorkflowSummaryLength)
	require.Equal(t, uint64(64), migrated.MaxAgentTypeLength)
	require.Equal(t, uint64(2048), migrated.MaxCoverUriLength)
	require.Equal(t, uint64(2048), migrated.MaxMetadataUriLength)
	require.NoError(t, migrated.Validate())
}

func TestMigrate2To3RejectsLegacyRecordsBeyondNewSafetyBoundsWithoutWritingParams(t *testing.T) {
	f := initFixture(t)
	legacyParams := types.DefaultParams()
	legacyParams.MaxAgentTypeLength = 0
	legacyParams.MaxCoverUriLength = 0
	legacyParams.MaxMetadataUriLength = 0
	require.NoError(t, f.keeper.Params.Set(f.ctx, legacyParams))
	require.NoError(t, f.keeper.SetAgent(f.ctx, validStoredAgent(
		t,
		// v2 允许任意长度；v3 不能在参数写入后才发现该记录会变成不可查询状态。
		strings.Repeat("类", 65),
		"",
		"",
	)))

	err := f.keeper.Migrate2To3(f.ctx)

	require.ErrorContains(t, err, "length exceeds")
	stored, getErr := f.keeper.Params.Get(f.ctx)
	require.NoError(t, getErr)
	// 迁移应先验证全部旧记录再落新 Params；失败时保留 v2 零字段，交给升级事务整体回滚。
	require.Zero(t, stored.MaxAgentTypeLength)
	require.Zero(t, stored.MaxCoverUriLength)
	require.Zero(t, stored.MaxMetadataUriLength)
}
