package cmd

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"cosmossdk.io/log/v2"
	confixcmd "cosmossdk.io/tools/confix/cmd"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/debug"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/pruning"
	"github.com/cosmos/cosmos-sdk/client/rpc"
	"github.com/cosmos/cosmos-sdk/client/snapshot"
	"github.com/cosmos/cosmos-sdk/server"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authcmd "github.com/cosmos/cosmos-sdk/x/auth/client/cli"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutilcli "github.com/cosmos/cosmos-sdk/x/genutil/client/cli"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	cosmosevmcmd "github.com/cosmos/evm/client"
	cosmosevmserver "github.com/cosmos/evm/server"
	cosmosevmflags "github.com/cosmos/evm/server/flags"

	"orchain/app"
)

func initRootCmd(
	rootCmd *cobra.Command,
	txConfig client.TxConfig,
	basicManager module.BasicManager,
) {
	rootCmd.AddCommand(
		newOriginsInitCmd(basicManager),
		NewInPlaceTestnetCmd(),
		NewTestnetMultiNodeCmd(basicManager, banktypes.GenesisBalancesIterator{}),
		newMainnetGenesisCmd(),
		debug.Cmd(),
		confixcmd.ConfigCommand(),
		pruning.Cmd(newApp, app.DefaultNodeHome),
		snapshot.Cmd(newApp),
	)
	cosmosevmserver.AddCommands(
		rootCmd,
		cosmosevmserver.NewDefaultStartOptions(func(l log.Logger, d dbm.DB, ao servertypes.AppOptions) cosmosevmserver.Application {
			return newApp(l, d, ao).(cosmosevmserver.Application)
		}, app.DefaultNodeHome),
		appExport,
		addModuleInitFlags,
	)

	// 普通 gentx 复用项目佣金默认值；只修改默认值，保留用户显式传参的优先级。
	genesisCmd := genutilcli.Commands(txConfig, basicManager, app.DefaultNodeHome)
	gentxCmd, _, err := genesisCmd.Find([]string{"gentx"})
	if err != nil {
		panic(err)
	}
	commission := defaultValidatorCommissionRates()
	for name, value := range map[string]string{
		"commission-rate":            commission.Rate.String(),
		"commission-max-rate":        commission.MaxRate.String(),
		"commission-max-change-rate": commission.MaxChangeRate.String(),
	} {
		flag := gentxCmd.Flags().Lookup(name)
		if flag == nil {
			panic("gentx 缺少佣金参数：" + name)
		}
		if err := flag.Value.Set(value); err != nil {
			panic(err)
		}
		flag.DefValue = value
	}

	// 添加 keyring、辅助 RPC、query、genesis 和 tx 子命令。
	rootCmd.AddCommand(
		server.StatusCommand(),
		genesisCmd,
		queryCommand(),
		txCommand(),
		cosmosevmcmd.KeyCommands(app.DefaultNodeHome, false),
	)
}

// newOriginsInitCmd 包装 Cosmos SDK 普通 init，在上游完整生成节点文件后校准顶层共识参数。
func newOriginsInitCmd(basicManager module.BasicManager) *cobra.Command {
	initCmd := genutilcli.InitCmd(basicManager, app.DefaultNodeHome)
	upstreamRunE := initCmd.RunE
	initCmd.RunE = func(cmd *cobra.Command, args []string) error {
		// 必须先让上游完成私钥、节点文件和完整 Genesis 创建；上游失败时禁止触碰半成品。
		if err := upstreamRunE(cmd, args); err != nil {
			return err
		}
		clientCtx := client.GetClientContextFromCmd(cmd)
		genesisPath := filepath.Join(clientCtx.HomeDir, "config", "genesis.json")
		return patchInitializedConsensusCadence(genesisPath)
	}
	return initCmd
}

// patchInitializedConsensusCadence 读取 SDK AppGenesis，保留其余顶层字段并写回 500ms 等效证据窗口。
func patchInitializedConsensusCadence(genesisPath string) error {
	appGenesis, err := genutiltypes.AppGenesisFromFile(genesisPath)
	if err != nil {
		return fmt.Errorf("read initialized genesis: %w", err)
	}
	if appGenesis.Consensus == nil || appGenesis.Consensus.Params == nil {
		return fmt.Errorf("initialized genesis is missing consensus params")
	}
	// helper 只修改 Evidence 块数年龄；用户选择的共识公钥类型以及块容量、Gas 和时间窗口必须保留。
	if err := app.ApplyOriginsConsensusCadence(appGenesis.Consensus.Params); err != nil {
		return fmt.Errorf("apply Origins consensus cadence: %w", err)
	}
	if err := genutil.ExportGenesisFile(appGenesis, genesisPath); err != nil {
		return fmt.Errorf("write initialized genesis: %w", err)
	}
	return nil
}

// addModuleInitFlags 为 start 命令补充 Origins 固定模块初始化 flag。
func addModuleInitFlags(startCmd *cobra.Command) {
	// Cosmos EVM 上游默认使用通用示例链 ID，这里保留 Origins 测试网默认值。
	// 主网入口显式传入主网 ID，应用也会根据主网 Genesis 选择对应签名域。
	if flag := startCmd.Flags().Lookup(cosmosevmflags.EVMChainID); flag != nil {
		_ = flag.Value.Set("786002")
		flag.DefValue = "786002"
	}
}

func queryCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "query",
		Aliases:                    []string{"q"},
		Short:                      "Querying subcommands",
		DisableFlagParsing:         false,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		rpc.WaitTxCmd(),
		rpc.ValidatorCommand(),
		server.QueryBlockCmd(),
		authcmd.QueryTxsByEventsCmd(),
		server.QueryBlocksCmd(),
		authcmd.QueryTxCmd(),
		server.QueryBlockResultsCmd(),
	)

	return cmd
}

func txCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "tx",
		Short:                      "Transactions subcommands",
		DisableFlagParsing:         false,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		authcmd.GetSignCommand(),
		authcmd.GetSignBatchCommand(),
		authcmd.GetMultiSignCommand(),
		authcmd.GetMultiSignBatchCmd(),
		authcmd.GetValidateSignaturesCommand(),
		flags.LineBreak,
		authcmd.GetBroadcastCommand(),
		authcmd.GetEncodeCommand(),
		authcmd.GetDecodeCommand(),
		authcmd.GetSimulateCmd(),
	)

	return cmd
}

// newApp 创建 origins 链应用实例。
func newApp(
	logger log.Logger,
	db dbm.DB,
	appOpts servertypes.AppOptions,
) servertypes.Application {
	baseappOptions := server.DefaultBaseappOptions(appOpts)

	return app.New(
		logger, db, nil, true,
		appOpts,
		baseappOptions...,
	)
}

// appExport 创建应用实例，并按可选高度导出链状态。
func appExport(
	logger log.Logger,
	db dbm.DB,
	height int64,
	forZeroHeight bool,
	jailAllowedAddrs []string,
	appOpts servertypes.AppOptions,
	modulesToExport []string,
) (servertypes.ExportedApp, error) {
	var bApp *app.App

	// x/upgrade 会使用 home flag，因此这里先检查，便于提前返回更清晰的错误。
	homePath, ok := appOpts.Get(flags.FlagHome).(string)
	if !ok || homePath == "" {
		return servertypes.ExportedApp{}, errors.New("application home not set")
	}

	viperAppOpts, ok := appOpts.(*viper.Viper)
	if !ok {
		return servertypes.ExportedApp{}, errors.New("appOpts is not viper.Viper")
	}

	appOpts = viperAppOpts
	if height != -1 {
		bApp = app.New(logger, db, nil, false, appOpts)
		if err := bApp.LoadHeight(height); err != nil {
			return servertypes.ExportedApp{}, err
		}
	} else {
		bApp = app.New(logger, db, nil, true, appOpts)
	}

	return bApp.ExportAppStateAndValidators(forZeroHeight, jailAllowedAddrs, modulesToExport)
}
