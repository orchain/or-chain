package app

import (
	runtimev1alpha1 "cosmossdk.io/api/cosmos/app/runtime/v1alpha1"
	appv1alpha1 "cosmossdk.io/api/cosmos/app/v1alpha1"
	authmodulev1 "cosmossdk.io/api/cosmos/auth/module/v1"
	authzmodulev1 "cosmossdk.io/api/cosmos/authz/module/v1"
	bankmodulev1 "cosmossdk.io/api/cosmos/bank/module/v1"
	consensusmodulev1 "cosmossdk.io/api/cosmos/consensus/module/v1"
	distrmodulev1 "cosmossdk.io/api/cosmos/distribution/module/v1"
	evidencemodulev1 "cosmossdk.io/api/cosmos/evidence/module/v1"
	feegrantmodulev1 "cosmossdk.io/api/cosmos/feegrant/module/v1"
	genutilmodulev1 "cosmossdk.io/api/cosmos/genutil/module/v1"
	govmodulev1 "cosmossdk.io/api/cosmos/gov/module/v1"
	mintmodulev1 "cosmossdk.io/api/cosmos/mint/module/v1"
	paramsmodulev1 "cosmossdk.io/api/cosmos/params/module/v1"
	slashingmodulev1 "cosmossdk.io/api/cosmos/slashing/module/v1"
	stakingmodulev1 "cosmossdk.io/api/cosmos/staking/module/v1"
	txconfigv1 "cosmossdk.io/api/cosmos/tx/config/v1"
	upgrademodulev1 "cosmossdk.io/api/cosmos/upgrade/module/v1"
	vestingmodulev1 "cosmossdk.io/api/cosmos/vesting/module/v1"
	"cosmossdk.io/depinject/appconfig"
	circuitmodulev1 "github.com/cosmos/cosmos-sdk/contrib/api/cosmos/circuit/module/v1"
	nftmodulev1 "github.com/cosmos/cosmos-sdk/contrib/api/cosmos/nft/module/v1"
	_ "github.com/cosmos/cosmos-sdk/contrib/x/circuit" // 仅导入模块注册副作用。
	circuittypes "github.com/cosmos/cosmos-sdk/contrib/x/circuit/types"
	"github.com/cosmos/cosmos-sdk/contrib/x/nft"
	_ "github.com/cosmos/cosmos-sdk/contrib/x/nft/module" // 仅导入模块注册副作用。
	"github.com/cosmos/cosmos-sdk/runtime"
	_ "github.com/cosmos/cosmos-sdk/x/auth/tx/config"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	_ "github.com/cosmos/cosmos-sdk/x/auth/vesting" // 仅导入模块注册副作用。
	_ "github.com/cosmos/cosmos-sdk/x/evidence"     // 仅导入模块注册副作用。
	evidencetypes "github.com/cosmos/cosmos-sdk/x/evidence/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"
	_ "github.com/cosmos/cosmos-sdk/x/feegrant/module" // 仅导入模块注册副作用。
	_ "github.com/cosmos/cosmos-sdk/x/upgrade"         // 仅导入模块注册副作用。
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"

	// 仅导入 vesting 模块注册副作用。
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	_ "github.com/cosmos/cosmos-sdk/x/authz/module" // 仅导入模块注册副作用。
	_ "github.com/cosmos/cosmos-sdk/x/bank"         // 仅导入模块注册副作用。
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	_ "github.com/cosmos/cosmos-sdk/x/consensus" // 仅导入模块注册副作用。
	consensustypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	_ "github.com/cosmos/cosmos-sdk/x/distribution" // 仅导入模块注册副作用。
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	_ "github.com/cosmos/cosmos-sdk/x/gov" // 仅导入模块注册副作用。
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	_ "github.com/cosmos/cosmos-sdk/x/mint" // 仅导入模块注册副作用。
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	_ "github.com/cosmos/cosmos-sdk/x/params" // 仅导入模块注册副作用。
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	_ "github.com/cosmos/cosmos-sdk/x/slashing" // 仅导入模块注册副作用。
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	_ "github.com/cosmos/cosmos-sdk/x/staking" // 仅导入模块注册副作用。
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	erc20moduletypes "github.com/cosmos/evm/x/erc20/types"
	feemarketmoduletypes "github.com/cosmos/evm/x/feemarket/types"
	evmmoduletypes "github.com/cosmos/evm/x/vm/types"
	icatypes "github.com/cosmos/ibc-go/v11/modules/apps/27-interchain-accounts/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v11/modules/apps/transfer/types"
	ibcexported "github.com/cosmos/ibc-go/v11/modules/core/exported"
	_ "orchain/x/ortokenomics/module"
	ortokenomicsmoduletypes "orchain/x/ortokenomics/types"
	_ "orchain/x/registry/module"
	registrymoduletypes "orchain/x/registry/types"
	_ "orchain/x/resource/module"
	resourcemoduletypes "orchain/x/resource/types"
	_ "orchain/x/run/module"
	runmoduletypes "orchain/x/run/types"
)

var (
	// moduleAccPerms 决定哪些模块账户可以铸币、销毁或质押。
	// 这类权限会影响 BankKeeper 的模块转账能力，阅读资金流时应先确认这里是否给了模块账户权限。
	moduleAccPerms = []*authmodulev1.ModuleAccountPermission{
		// OR Tokenomics 在下一块开始时销毁上一块净 OR Gas 费的 80%；激活前历史高度仍全部销毁。
		{Account: authtypes.FeeCollectorName, Permissions: []string{authtypes.Burner}},
		{Account: distrtypes.ModuleName},
		{Account: minttypes.ModuleName, Permissions: []string{authtypes.Minter}},
		// OR Tokenomics 是唯一会新增 OR 的自定义模块；新币立即转入 FeeCollector，
		// 本账户只留下待分配的 20% Gas 和整数尾差，复用现有账户避免新增共识账本。
		{Account: ortokenomicsmoduletypes.ModuleName, Permissions: []string{authtypes.Minter}},
		{Account: stakingtypes.BondedPoolName, Permissions: []string{authtypes.Burner, stakingtypes.ModuleName}},
		{Account: stakingtypes.NotBondedPoolName, Permissions: []string{authtypes.Burner, stakingtypes.ModuleName}},
		{Account: govtypes.ModuleName, Permissions: []string{authtypes.Burner}},
		{Account: nft.ModuleName},
		{Account: ibctransfertypes.ModuleName, Permissions: []string{authtypes.Minter, authtypes.Burner}},
		{Account: icatypes.ModuleName},
		// Cosmos EVM 与 ERC20 模块需要官方集成要求的铸销权限，用于原生资产和 EVM 资产映射。
		{Account: evmmoduletypes.ModuleName, Permissions: []string{authtypes.Minter, authtypes.Burner}},
		{Account: erc20moduletypes.ModuleName, Permissions: []string{authtypes.Minter, authtypes.Burner}},
		{Account: feemarketmoduletypes.ModuleName},
		// Resource 模块账户只保管租约预付款，不允许自行铸币、销毁或质押；
		// 所有转入、释放和退款都必须通过 Resource Keeper 的租约状态机执行。
		{Account: resourcemoduletypes.ModuleName},
		// blocked account addresses 标记默认禁止接收普通转账的模块账户。
	}
	// blockAccAddrs 是传给 x/bank BlockedModuleAccountsOverride 的“模块账户名”集合。
	// Cosmos SDK 会把这些名字转换成 NewModuleAddress(name)，因此这里不能放 0x precompile 地址；
	// 固定 EVM/precompile 地址由 app/bank_restrictions.go 的 send restriction 单独拦截。
	// Resource 的确定性模块地址承接租约托管资金；Registry、Run 虽不注册资金模块账户，
	// 其确定性地址同样没有私钥。三者都必须阻止普通转账误入或绕过业务状态机；
	// 加入本列表不代表它们都注册为 Auth 模块账户，例如 Run 使用 creator -> payee 直达结算。
	// 未放入这里的模块账户可以接收普通 MsgSend，例如 gov 模块需要接收治理相关资金。
	blockAccAddrs = []string{
		authtypes.FeeCollectorName,
		distrtypes.ModuleName,
		minttypes.ModuleName,
		ortokenomicsmoduletypes.ModuleName,
		stakingtypes.BondedPoolName,
		stakingtypes.NotBondedPoolName,
		nft.ModuleName,
		ibctransfertypes.ModuleName,
		icatypes.ModuleName,
		registrymoduletypes.ModuleName,
		runmoduletypes.ModuleName,
		resourcemoduletypes.ModuleName,
		erc20moduletypes.ModuleName,
		feemarketmoduletypes.ModuleName,
		evmmoduletypes.ModuleName,
		// 以下模块账户允许接收资金：
		// govtypes.ModuleName 需要接收治理相关资金。
	}

	// application configuration 是 depinject 使用的应用模块配置。
	// 阅读模块生命周期时重点看 PreBlockers、BeginBlockers、EndBlockers、InitGenesis 四组顺序；
	// 它们共同决定同一区块内各模块状态变化的先后关系。
	appConfig = appconfig.Compose(&appv1alpha1.Config{
		Modules: []*appv1alpha1.ModuleConfig{
			{
				Name: runtime.ModuleName,
				Config: appconfig.WrapAny(&runtimev1alpha1.Module{
					AppName: Name,
					// 注意：upgrade 模块必须优先执行。
					PreBlockers: []string{
						upgradetypes.ModuleName,
						authtypes.ModuleName,
						evmmoduletypes.ModuleName},
					// BeginBlock 中 slashing 必须在 distr.BeginBlocker 之后执行，
					// 这样验证者手续费池不会残留余额，从而保持 CanWithdrawInvariant 不变式。
					// 注意：当 HistoricalEntries 参数大于 0 时，staking 模块必须参与 BeginBlock。
					BeginBlockers: []string{
						minttypes.ModuleName,
						// 必须先销毁上一块 Gas 的 80%、将 20% 单独分给超级节点，
						// 再把本块增发奖励送入 FeeCollector，由 distribution 按原规则分给全体有效节点。
						ortokenomicsmoduletypes.ModuleName,
						distrtypes.ModuleName,
						slashingtypes.ModuleName,
						evidencetypes.ModuleName,
						stakingtypes.ModuleName,
						authz.ModuleName,
						// ibc modules 保持 IBC 栈的 BeginBlock 执行顺序。
						ibcexported.ModuleName,
						// chain modules 是 Origins 自定义业务模块和 Cosmos EVM 模块。
						registrymoduletypes.ModuleName, runmoduletypes.ModuleName, resourcemoduletypes.ModuleName, erc20moduletypes.ModuleName, feemarketmoduletypes.ModuleName, evmmoduletypes.ModuleName},
					EndBlockers: []string{
						// SDK 0.54 要求 Bank 首先完成区块收尾；不启用可选并行费用结算。
						banktypes.ModuleName,
						govtypes.ModuleName,
						// 预约退出在目标块奖励完成后生效，并必须先于 Staking 计算下一高度验证者集合。
						ortokenomicsmoduletypes.ModuleName,
						stakingtypes.ModuleName,
						feegrant.ModuleName,
						// chain modules 是 Origins 自定义业务模块和 Cosmos EVM 模块。
						registrymoduletypes.ModuleName, runmoduletypes.ModuleName, resourcemoduletypes.ModuleName, erc20moduletypes.ModuleName, feemarketmoduletypes.ModuleName, evmmoduletypes.ModuleName},
					// 当 ModuleName 与 StoreKey 名称不一致时，需要在这里显式覆盖 store key。
					OverrideStoreKeys: []*runtimev1alpha1.StoreKeyConfig{
						{
							ModuleName: authtypes.ModuleName,
							KvStoreKey: "acc",
						},
					},
					// 创世注册交易走正常 ante 处理。Genutil 放在最后，等待账户、质押和 EVM 币种初始化。
					InitGenesis: []string{
						consensustypes.ModuleName,
						authtypes.ModuleName,
						banktypes.ModuleName,
						distrtypes.ModuleName,
						stakingtypes.ModuleName,
						ortokenomicsmoduletypes.ModuleName,
						slashingtypes.ModuleName,
						govtypes.ModuleName,
						minttypes.ModuleName,
						evidencetypes.ModuleName,
						authz.ModuleName,
						feegrant.ModuleName,
						vestingtypes.ModuleName,
						nft.ModuleName,
						upgradetypes.ModuleName,
						circuittypes.ModuleName,
						// ibc modules 保持 IBC 栈的 genesis 初始化顺序。
						ibcexported.ModuleName,
						ibctransfertypes.ModuleName,
						icatypes.ModuleName,
						// chain modules 是 Origins 自定义业务模块和 Cosmos EVM 模块。
						registrymoduletypes.ModuleName, runmoduletypes.ModuleName, resourcemoduletypes.ModuleName, erc20moduletypes.ModuleName, feemarketmoduletypes.ModuleName, evmmoduletypes.ModuleName,
						genutiltypes.ModuleName,
					},
				}),
			},
			{
				Name: authtypes.ModuleName,
				Config: appconfig.WrapAny(&authmodulev1.Module{
					Bech32Prefix:                AccountAddressPrefix,
					ModuleAccountPermissions:    moduleAccPerms,
					EnableUnorderedTransactions: true,
					// 默认模块 authority 是治理模块，也可以按下面方式配置：
					// Authority: "group", // 使用模块名设置自定义模块 authority。
					// Authority: "cosmos1cwwv22j5ca08ggdv9c2uky355k908694z577tv", // 使用具体地址设置 authority。
				}),
			},
			{
				Name:   vestingtypes.ModuleName,
				Config: appconfig.WrapAny(&vestingmodulev1.Module{}),
			},
			{
				Name: banktypes.ModuleName,
				Config: appconfig.WrapAny(&bankmodulev1.Module{
					BlockedModuleAccountsOverride: getBlockAccAddrs(),
				}),
			},
			{
				Name: stakingtypes.ModuleName,
				// 标准治理不能绕过 Admin Wallet；实际更新由 x/ortokenomics 校验 Admin 后调用 keeper。
				Config: appconfig.WrapAny(&stakingmodulev1.Module{Authority: ortokenomicsmoduletypes.ModuleName}),
			},
			{
				Name:   slashingtypes.ModuleName,
				Config: appconfig.WrapAny(&slashingmodulev1.Module{Authority: ortokenomicsmoduletypes.ModuleName}),
			},
			{
				Name:   "tx",
				Config: appconfig.WrapAny(&txconfigv1.Config{}),
			},
			{
				Name:   genutiltypes.ModuleName,
				Config: appconfig.WrapAny(&genutilmodulev1.Module{}),
			},
			{
				Name:   authz.ModuleName,
				Config: appconfig.WrapAny(&authzmodulev1.Module{}),
			},
			{
				Name:   upgradetypes.ModuleName,
				Config: appconfig.WrapAny(&upgrademodulev1.Module{Authority: ortokenomicsmoduletypes.ModuleName}),
			},
			{
				Name:   distrtypes.ModuleName,
				Config: appconfig.WrapAny(&distrmodulev1.Module{}),
			},
			{
				Name:   evidencetypes.ModuleName,
				Config: appconfig.WrapAny(&evidencemodulev1.Module{}),
			},
			{
				Name: minttypes.ModuleName,
				// 锁住标准 x/mint 参数，避免治理重新开启第二条通胀通道。
				Config: appconfig.WrapAny(&mintmodulev1.Module{Authority: ortokenomicsmoduletypes.ModuleName}),
			},
			{
				Name:   nft.ModuleName,
				Config: appconfig.WrapAny(&nftmodulev1.Module{}),
			},
			{
				Name:   feegrant.ModuleName,
				Config: appconfig.WrapAny(&feegrantmodulev1.Module{}),
			},
			{
				Name:   govtypes.ModuleName,
				Config: appconfig.WrapAny(&govmodulev1.Module{}),
			},
			{
				Name:   consensustypes.ModuleName,
				Config: appconfig.WrapAny(&consensusmodulev1.Module{}),
			},
			{
				Name:   circuittypes.ModuleName,
				Config: appconfig.WrapAny(&circuitmodulev1.Module{}),
			},
			{
				Name:   paramstypes.ModuleName,
				Config: appconfig.WrapAny(&paramsmodulev1.Module{}),
			},
			{
				Name:   ortokenomicsmoduletypes.ModuleName,
				Config: appconfig.WrapAny(&ortokenomicsmoduletypes.Module{}),
			},
			{
				Name:   registrymoduletypes.ModuleName,
				Config: appconfig.WrapAny(&registrymoduletypes.Module{}),
			}, {
				Name:   runmoduletypes.ModuleName,
				Config: appconfig.WrapAny(&runmoduletypes.Module{}),
			}, {
				Name:   resourcemoduletypes.ModuleName,
				Config: appconfig.WrapAny(&resourcemoduletypes.Module{}),
			}},
	})
)

func getBlockAccAddrs() []string {
	// x/bank 的 BlockedModuleAccountsOverride 只接受模块账户名；
	// 返回副本可以避免多次 app 初始化或测试调用时修改包级配置并引入重复项。
	return appendUniqueBlockedAddresses(nil, blockAccAddrs...)
}

func appendUniqueBlockedAddresses(existing []string, candidates ...string) []string {
	seen := make(map[string]struct{}, len(existing)+len(candidates))
	updated := make([]string, 0, len(existing)+len(candidates))
	for _, address := range existing {
		if _, ok := seen[address]; ok {
			continue
		}
		seen[address] = struct{}{}
		updated = append(updated, address)
	}
	for _, address := range candidates {
		if _, ok := seen[address]; ok {
			continue
		}
		seen[address] = struct{}{}
		updated = append(updated, address)
	}
	return updated
}
