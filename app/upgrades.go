package app

import (
	"context"
	"fmt"

	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"

	pc "orchain/precompiles/origins"
	registrytypes "orchain/x/registry/types"
)

const (
	// 只有标准升级计划到达目标高度才激活管理入口，重启旧节点不自动改参数。
	AdminEVMUpgradeName = "origins-admin-evm-v1"
	// FullBugRemediationUpgradeName 是本次存量链执行 Registry v2→v3 状态迁移的固定治理 Plan 名称。
	// 名称属于链上共识输入，不能使用会变化的 Git 描述或镜像 version。
	FullBugRemediationUpgradeName = "full-bug-remediation-v1"

	// BusinessParamsAdminUpgradeName 标识本次权限规则升级；由全体验证节点在协调高度启用。
	// 与历史一次性修复名称分开，避免重新使用已执行过的计划。
	BusinessParamsAdminUpgradeName = "business-params-admin-v1"

	// TestnetCommunityTaxUpgradeName 是存量测试链将社区税对齐到生产值的一次性升级计划名称。
	TestnetCommunityTaxUpgradeName = "testnet-community-tax-zero-v1"

	// SDKAndEVMSecurityPatchUpgradeName 在约定高度启用新 SDK 和 EVM，同时执行已注册的状态迁移。
	SDKAndEVMSecurityPatchUpgradeName = "sdk-evm-security-patch-v1"

	// FullBugRemediationActivationHeight 是 origins-dev-2 存量测试链执行 Registry v2→v3
	// 确定性迁移的唯一固定高度。固定绝对高度可确保四个共识节点在同一区块执行完全相同的迁移，
	// 不能改成环境变量、当前高度加偏移量或节点本地配置，否则节点可能产生不同 AppHash。
	FullBugRemediationActivationHeight int64 = 348_000
)

// registerOriginsUpgradeHandlers 在 ModuleManager 与 Configurator 完成装配后注册项目升级入口。
// 本次没有新增或删除 KV store，只运行各模块已经注册的逐版本迁移，因此不设置 UpgradeStoreLoader。
func (app *App) registerOriginsUpgradeHandlers() {
	app.UpgradeKeeper.SetUpgradeHandler(AdminEVMUpgradeName, func(ctx context.Context, _ upgradetypes.Plan, versions module.VersionMap) (module.VersionMap, error) {
		sdkCtx := sdk.UnwrapSDKContext(ctx)
		params := app.EVMKeeper.GetParams(sdkCtx)
		// 已含 0904 的新创世直接返回，不重复追加，不影响原有静态预编译和资产参数。
		if app.EVMKeeper.IsAvailableStaticPrecompile(&params, pc.AdminAddress) {
			return versions, nil
		}
		return versions, app.EVMKeeper.EnableStaticPrecompiles(sdkCtx, pc.AdminAddress)
	})
	app.UpgradeKeeper.SetUpgradeHandler(
		SDKAndEVMSecurityPatchUpgradeName,
		func(ctx context.Context, _ upgradetypes.Plan, fromVersionMap module.VersionMap) (module.VersionMap, error) {
			// SDK v0.54.5 注册了 feegrant v2 到 v3 的迁移，由模块管理器依据链上的实际版本执行。
			return app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVersionMap)
		},
	)
	app.UpgradeKeeper.SetUpgradeHandler(
		BusinessParamsAdminUpgradeName,
		func(ctx context.Context, _ upgradetypes.Plan, fromVersionMap module.VersionMap) (module.VersionMap, error) {
			// 三个模块注册了无状态变更迁移；SDK 保存新版本表，原业务状态保持原样。
			return app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVersionMap)
		},
	)
	app.UpgradeKeeper.SetUpgradeHandler(
		FullBugRemediationUpgradeName,
		func(ctx context.Context, _ upgradetypes.Plan, fromVersionMap module.VersionMap) (module.VersionMap, error) {
			return app.runFullBugRemediationMigrations(ctx, fromVersionMap)
		},
	)
	app.UpgradeKeeper.SetUpgradeHandler(
		TestnetCommunityTaxUpgradeName,
		func(ctx context.Context, _ upgradetypes.Plan, fromVersionMap module.VersionMap) (module.VersionMap, error) {
			// 生产创世已经设置社区税，存量测试链的修复不得写入其他链的分配状态。
			if sdk.UnwrapSDKContext(ctx).ChainID() != "origins-dev-2" {
				return fromVersionMap, nil
			}
			params, err := app.DistrKeeper.Params.Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("读取社区税升级前的分配参数: %w", err)
			}
			// 仅更新未来分配使用的社区税，保留社区池账本、其他参数和模块版本。
			params.CommunityTax = sdkmath.LegacyZeroDec()
			return fromVersionMap, app.DistrKeeper.Params.Set(ctx, params)
		},
	)
}

// installFullBugRemediationPreBlocker 包装 SDK 标准 PreBlocker，在固定高度补执行存量测试链
// 遗漏的模块版本迁移。它保留上游 upgrade 模块的治理升级逻辑，并且只允许目标测试链执行，
// 从而不会把测试环境的一次性修复错误带到其他 chain-id。
func (app *App) installFullBugRemediationPreBlocker() {
	upstream := app.BaseApp.PreBlocker()
	if upstream == nil {
		// App.New 在 runtime.Load 之前安装本包装器，而 SDK Load 只会在 BaseApp 钩子为空时装配标准入口。
		// 此时必须绑定 runtime 的真实模块分发方法；捕获 nil 会永久跳过 upgrade/auth/EVM PreBlocker，
		// 导致合法计划虽然落库，却既不按高度停机也不执行迁移。模块顺序仍由后续 Load 按 app_config 设置。
		upstream = app.App.PreBlocker
	}
	app.SetPreBlocker(func(ctx sdk.Context, req *abci.RequestFinalizeBlock) (*sdk.ResponsePreBlock, error) {
		// BaseApp 会无条件读取返回对象中的 ConsensusParamsChanged；即使上游没有安装处理器或
		// 合法地返回 nil，也必须提供非空响应，避免节点在重放下一块时发生 nil 指针崩溃。
		response := &sdk.ResponsePreBlock{}
		if upstream != nil {
			upstreamResponse, err := upstream(ctx, req)
			if err != nil {
				return nil, err
			}
			if upstreamResponse != nil {
				response = upstreamResponse
			}
		}

		if ctx.BlockHeight() != FullBugRemediationActivationHeight || ctx.ChainID() != "origins-dev-2" {
			// 这是一条测试链专用的一次性迁移；其他 chain-id 即使到达相同高度也必须保持原有共识流程，
			// 不能因 Origins 测试环境的修复常量而停链或修改状态。
			return response, nil
		}
		if err := app.applyFullBugRemediationVersionMap(ctx); err != nil {
			return nil, fmt.Errorf("执行 %s 确定性状态迁移失败: %w", FullBugRemediationUpgradeName, err)
		}
		return response, nil
	})
}

// applyFullBugRemediationVersionMap 读取并原子更新 upgrade keeper 中的真实模块版本表。
// Registry 已经是 v3 时直接返回，使区块重放、状态同步与新 Genesis 都保持幂等；缺失或早于 v2
// 则拒绝猜测迁移路径，避免在未知历史状态上写入不可信数据。
func (app *App) applyFullBugRemediationVersionMap(ctx sdk.Context) error {
	fromVersionMap, err := app.UpgradeKeeper.GetModuleVersionMap(ctx)
	if err != nil {
		return fmt.Errorf("读取模块版本表失败: %w", err)
	}
	registryVersion, exists := fromVersionMap[registrytypes.ModuleName]
	if !exists || registryVersion < 2 {
		return fmt.Errorf("registry 模块版本无效: version=%d exists=%t", registryVersion, exists)
	}
	currentRegistryVersion := app.ModuleManager.GetVersionMap()[registrytypes.ModuleName]
	if registryVersion > currentRegistryVersion {
		return fmt.Errorf("registry 模块版本 %d 高于当前二进制支持的 %d", registryVersion, currentRegistryVersion)
	}
	if registryVersion == currentRegistryVersion {
		return nil
	}

	toVersionMap, err := app.runFullBugRemediationMigrations(ctx, fromVersionMap)
	if err != nil {
		return err
	}
	return app.UpgradeKeeper.SetModuleVersionMap(ctx, toVersionMap)
}

// runFullBugRemediationMigrations 通过 Cosmos SDK ModuleManager 比较链上旧版本表与当前 ConsensusVersion；
// 例如 Registry=2、当前=3 时只执行已注册的 Migrate2To3，并把其余已经最新的模块保持不变。
func (app *App) runFullBugRemediationMigrations(
	ctx context.Context,
	fromVersionMap module.VersionMap,
) (module.VersionMap, error) {
	return app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVersionMap)
}
