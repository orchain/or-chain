package app

import (
	"github.com/cosmos/cosmos-sdk/client"
	evmante "github.com/cosmos/evm/ante"
	antetypes "github.com/cosmos/evm/ante/types"
	"github.com/ethereum/go-ethereum/common"
)

// setAnteHandler 设置应用交易前置校验处理器，并接入 Cosmos EVM 的动态 fee 与 pending 交易监听。
func (app *App) setAnteHandler(txConfig client.TxConfig, maxGasWanted uint64) {
	options := evmante.HandlerOptions{
		Cdc:                    app.appCodec,
		AccountKeeper:          app.AuthKeeper,
		BankKeeper:             app.BankKeeper,
		ExtensionOptionChecker: antetypes.HasDynamicFeeExtensionOption,
		EvmKeeper:              app.EVMKeeper,
		FeegrantKeeper:         app.FeeGrantKeeper,
		IBCKeeper:              app.IBCKeeper,
		FeeMarketKeeper:        app.FeeMarketKeeper,
		SignModeHandler:        txConfig.SignModeHandler(),
		SigGasConsumer:         evmante.SigVerificationGasConsumer,
		MaxTxGasWanted:         maxGasWanted,
		PendingTxListener: func(hash common.Hash) {
			for _, listener := range app.pendingTxListeners {
				listener(hash)
			}
		},
	}
	if err := options.Validate(); err != nil {
		panic(err)
	}

	// 应用 Codec 提供 protobuf signer 注解与 Cosmos EVM 自定义 signer 提取；
	// 平台执行器保护层依赖它识别 authz 嵌套 granter，缺失时会 fail-closed，因此生产装配必须显式传入。
	stakingPolicy := tokenomicsStakingPolicy{
		staking:      app.StakingKeeper,
		params:       app.OrtokenomicsKeeper,
		accountCodec: app.AuthKeeper.AddressCodec(),
	}
	stakingGuard := newTokenomicsStakingAnteHandler(evmante.NewAnteHandler(options), stakingPolicy)
	app.SetAnteHandler(newPlatformExecutorAnteHandlerWithAdmin(stakingGuard, app.appCodec, app.isDirectAdminMessage, app.configuredPlatformExecutorAddresses))
}
