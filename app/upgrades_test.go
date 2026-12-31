package app

import (
	"context"
	coreheader "cosmossdk.io/core/header"
	"errors"
	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"testing"

	"cosmossdk.io/log/v2"
	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
)

func TestFullBugRemediationUpgradeRunsRegistry2To3Migration(t *testing.T) {
	testApp := newAppForORGenesisTest()
	// 迁移在独立 CacheMultiStore 中执行，测试不需要构造含验证者的完整 Genesis，也不会污染共享 App 根状态。
	ctx := sdk.NewContext(testApp.CommitMultiStore().CacheMultiStore(), cmtproto.Header{Height: 100}, false, log.NewNopLogger())
	legacyParams := registrytypes.DefaultParams()
	legacyParams.MaxAgentTypeLength = 0
	legacyParams.MaxCoverUriLength = 0
	legacyParams.MaxMetadataUriLength = 0
	require.NoError(t, testApp.RegistryKeeper.Params.Set(ctx, legacyParams))

	fromVersionMap := testApp.ModuleManager.GetVersionMap()
	fromVersionMap[registrytypes.ModuleName] = 2
	toVersionMap, err := testApp.runFullBugRemediationMigrations(ctx, fromVersionMap)
	require.NoError(t, err)
	require.Equal(t, uint64(4), toVersionMap[registrytypes.ModuleName])

	migrated, err := testApp.RegistryKeeper.Params.Get(ctx)
	require.NoError(t, err)
	defaults := registrytypes.DefaultParams()
	// 升级只回填 v2 protobuf 中不存在的三个字段，已有名称/摘要限制和目录记录都由 keeper 迁移原样保留。
	require.Equal(t, defaults.MaxAgentTypeLength, migrated.MaxAgentTypeLength)
	require.Equal(t, defaults.MaxCoverUriLength, migrated.MaxCoverUriLength)
	require.Equal(t, defaults.MaxMetadataUriLength, migrated.MaxMetadataUriLength)
}

func TestFullBugRemediationUpgradeNameIsStable(t *testing.T) {
	// 治理 Plan name 是链上共识输入；部署脚本和二进制必须使用不会随版本展示名变化的固定字符串。
	require.Equal(t, "full-bug-remediation-v1", FullBugRemediationUpgradeName)
	// 激活高度同样是共识输入；测试防止后续维护误改后只更新部分节点，造成 AppHash 分叉。
	require.Equal(t, int64(348_000), FullBugRemediationActivationHeight)
}

func TestApplyFullBugRemediationVersionMapIsPersistentAndIdempotent(t *testing.T) {
	testApp := newAppForORGenesisTest()
	// 使用目标链和固定高度构造真实 SDK Context，覆盖线上 PreBlocker 调用迁移时的共识输入。
	ctx := sdk.NewContext(
		testApp.CommitMultiStore().CacheMultiStore(),
		cmtproto.Header{Height: FullBugRemediationActivationHeight, ChainID: "origins-dev-2"},
		false,
		log.NewNopLogger(),
	)
	legacyParams := registrytypes.DefaultParams()
	legacyParams.MaxAgentTypeLength = 0
	legacyParams.MaxCoverUriLength = 0
	legacyParams.MaxMetadataUriLength = 0
	require.NoError(t, testApp.RegistryKeeper.Params.Set(ctx, legacyParams))

	legacyVersionMap := testApp.ModuleManager.GetVersionMap()
	legacyVersionMap[registrytypes.ModuleName] = 2
	require.NoError(t, testApp.UpgradeKeeper.SetModuleVersionMap(ctx, legacyVersionMap))

	require.NoError(t, testApp.applyFullBugRemediationVersionMap(ctx))
	persistedVersionMap, err := testApp.UpgradeKeeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(4), persistedVersionMap[registrytypes.ModuleName])
	migratedParams, err := testApp.RegistryKeeper.Params.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, registrytypes.DefaultParams(), migratedParams)

	// 第二次执行模拟区块重放或恢复流程；版本已经是当前 v4 时不能重复修改状态或报错。
	require.NoError(t, testApp.applyFullBugRemediationVersionMap(ctx))
	replayedVersionMap, err := testApp.UpgradeKeeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	require.Equal(t, persistedVersionMap, replayedVersionMap)
}

func TestFullBugRemediationPreBlockerAlwaysReturnsNonNilResponse(t *testing.T) {
	testApp := newAppForORGenesisTest()
	for _, header := range []cmtproto.Header{
		// 非激活高度模拟绝大多数普通区块；BaseApp 会立即解引用返回响应，因此 nil 会让节点在启动重放时崩溃。
		{Height: FullBugRemediationActivationHeight - 1, ChainID: "origins-dev-2"},
		// 其他 chain-id 到达相同高度时必须无操作，不能被测试链的一次性迁移常量阻断。
		{Height: FullBugRemediationActivationHeight, ChainID: "other-chain"},
	} {
		ctx := sdk.NewContext(testApp.CommitMultiStore().CacheMultiStore(), header, false, log.NewNopLogger())
		response, err := testApp.BaseApp.PreBlocker()(ctx, &abci.RequestFinalizeBlock{})
		require.NoError(t, err)
		require.NotNil(t, response)
	}
}

func TestApplyFullBugRemediationVersionMapRejectsFutureRegistryVersion(t *testing.T) {
	testApp := newAppForORGenesisTest()
	ctx := sdk.NewContext(testApp.CommitMultiStore().CacheMultiStore(), cmtproto.Header{}, false, log.NewNopLogger())
	futureVersionMap := testApp.ModuleManager.GetVersionMap()
	futureVersionMap[registrytypes.ModuleName]++
	require.NoError(t, testApp.UpgradeKeeper.SetModuleVersionMap(ctx, futureVersionMap))

	err := testApp.applyFullBugRemediationVersionMap(ctx)
	require.ErrorContains(t, err, "高于当前二进制支持")
}

// TestScheduledUpgradeReachesSDKPreBlocker 覆盖实际 App.New/Load 装配，
// 防止在 SDK Load 前安装包装器时捕获 nil，导致标准升级计划虽然落库却永远不执行。
func TestScheduledUpgradeReachesSDKPreBlocker(t *testing.T) {
	chain := newAppForORGenesisTest()
	ctx := sdk.NewContext(chain.CommitMultiStore().CacheMultiStore(), cmtproto.Header{Height: 100, ChainID: SimAppChainID}, false, log.NewNopLogger())
	// SDK 升级模块使用 HeaderInfo，手工构造 Context 时也要给出与真实 FinalizeBlock 相同的高度。
	ctx = ctx.WithHeaderInfo(coreheader.Info{Height: 100, ChainID: SimAppChainID})
	sentinel := errors.New("SDK 升级钩子已被实际调用")
	called := false
	const name = "sdk-preblock-wiring-regression"
	// 在真实迁移前返回哨兵错误，避免该装配回归改写全局协议版本、访问文件或依赖完整 Genesis。
	chain.UpgradeKeeper.SetUpgradeHandler(name, func(context.Context, upgradetypes.Plan, module.VersionMap) (module.VersionMap, error) {
		called = true
		return nil, sentinel
	})
	require.NoError(t, chain.UpgradeKeeper.SetModuleVersionMap(ctx, chain.ModuleManager.GetVersionMap()))
	require.NoError(t, chain.UpgradeKeeper.ScheduleUpgrade(ctx, upgradetypes.Plan{Name: name, Height: 100}))
	_, err := chain.BaseApp.PreBlocker()(ctx, &abci.RequestFinalizeBlock{Height: 100})
	require.True(t, called, "已调度计划必须经过 SDK PreBlocker，不能只执行历史固定高度包装器")
	require.ErrorIs(t, err, sentinel)
}

func TestTestnetCommunityTaxUpgrade(t *testing.T) {
	const planName = "testnet-community-tax-zero-v1"
	tests := []struct {
		name    string
		chainID string
		before  sdkmath.LegacyDec
		after   sdkmath.LegacyDec
	}{
		{"测试链从百分之二调整到零", "origins-dev-2", sdkmath.LegacyMustNewDecFromStr("0.02"), sdkmath.LegacyZeroDec()},
		{"测试链已经为零", "origins-dev-2", sdkmath.LegacyZeroDec(), sdkmath.LegacyZeroDec()},
		{"生产链不修改社区税", "origins-1", sdkmath.LegacyMustNewDecFromStr("0.02"), sdkmath.LegacyMustNewDecFromStr("0.02")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain := newAppForORGenesisTest()
			require.True(t, chain.UpgradeKeeper.HasHandler(planName), "新二进制必须识别链上的固定升级计划名称")

			// 模拟升级高度，验证实际经过 SDK 的区块前处理及升级完成记录，而不是直接调用迁移函数。
			const height int64 = 100
			ctx := sdk.NewContext(chain.CommitMultiStore().CacheMultiStore(), cmtproto.Header{Height: height, ChainID: tc.chainID}, false, log.NewNopLogger())
			ctx = ctx.WithHeaderInfo(coreheader.Info{Height: height, ChainID: tc.chainID})
			versions := chain.ModuleManager.GetVersionMap()
			require.NoError(t, chain.UpgradeKeeper.SetModuleVersionMap(ctx, versions))

			// 保留一笔社区池历史入账，并关闭奖励地址变更，用于检测迁移是否覆盖其他分配状态。
			params := distrtypes.DefaultParams()
			params.CommunityTax = tc.before
			params.WithdrawAddrEnabled = false
			pool := distrtypes.InitialFeePool()
			pool.CommunityPool = sdk.NewDecCoins(sdk.NewInt64DecCoin("uor", 42))
			require.NoError(t, chain.DistrKeeper.Params.Set(ctx, params))
			require.NoError(t, chain.DistrKeeper.FeePool.Set(ctx, pool))
			require.NoError(t, chain.UpgradeKeeper.ScheduleUpgrade(ctx, upgradetypes.Plan{Name: planName, Height: height}))
			_, err := chain.BaseApp.PreBlocker()(ctx, &abci.RequestFinalizeBlock{Height: height})
			require.NoError(t, err)

			gotParams, err := chain.DistrKeeper.Params.Get(ctx)
			require.NoError(t, err)
			params.CommunityTax = tc.after
			require.Equal(t, params, gotParams)
			gotPool, err := chain.DistrKeeper.FeePool.Get(ctx)
			require.NoError(t, err)
			require.Equal(t, pool, gotPool)
			gotVersions, err := chain.UpgradeKeeper.GetModuleVersionMap(ctx)
			require.NoError(t, err)
			require.Equal(t, versions, gotVersions)
			doneHeight, err := chain.UpgradeKeeper.GetDoneHeight(ctx, planName)
			require.NoError(t, err)
			require.Equal(t, height, doneHeight)
		})
	}
}

func TestSDKAndEVMSecurityPatchUpgradeMigratesFeeGrant(t *testing.T) {
	chain := newAppForORGenesisTest()
	const name = "sdk-evm-security-patch-v1"
	const height int64 = 100
	require.True(t, chain.UpgradeKeeper.HasHandler(name), "新版二进制必须识别链上安全升级计划名称")

	// 用现网已有的 feegrant v2 版本表触发标准升级入口，验证其余模块版本保持原样。
	ctx := sdk.NewContext(chain.CommitMultiStore().CacheMultiStore(), cmtproto.Header{Height: height, ChainID: SimAppChainID}, false, log.NewNopLogger())
	ctx = ctx.WithHeaderInfo(coreheader.Info{Height: height, ChainID: SimAppChainID})
	versions := chain.ModuleManager.GetVersionMap()
	require.Equal(t, uint64(3), versions[feegrant.ModuleName])
	versions[feegrant.ModuleName] = 2
	// 存量链版本表仍有停用的 group 记录，SDK 应在迁移已装配模块时保留这条历史记录。
	versions["group"] = 2
	require.NoError(t, chain.UpgradeKeeper.SetModuleVersionMap(ctx, versions))
	require.NoError(t, chain.UpgradeKeeper.ScheduleUpgrade(ctx, upgradetypes.Plan{Name: name, Height: height}))
	_, err := chain.BaseApp.PreBlocker()(ctx, &abci.RequestFinalizeBlock{Height: height})
	require.NoError(t, err)

	migratedVersions, err := chain.UpgradeKeeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	versions[feegrant.ModuleName] = 3
	require.Equal(t, versions, migratedVersions)
	appliedHeight, err := chain.UpgradeKeeper.GetDoneHeight(ctx, name)
	require.NoError(t, err)
	require.Equal(t, height, appliedHeight)
}
