package cmd

import (
	cmtcfg "github.com/cometbft/cometbft/config"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	cosmosevmconfig "github.com/cosmos/evm/server/config"

	"orchain/app"
	"orchain/internal/chainprofile"
)

// initCometBFTConfig 用于覆盖默认 CometBFT 配置。
// 节点资源边界与成功提交后的等待时间属于本地节点配置；P2P、RPC 以及提案、投票超时继续沿用上游默认值。
func initCometBFTConfig() *cmtcfg.Config {
	cfg := cmtcfg.DefaultConfig()
	// EVM 0.7 的 Krakatoa 使用应用层交易池；新初始化配置必须采用 CometBFT app 模式。
	cfg.Mempool.Type = "app"

	// 上游默认 mempool 可以累计 1 GiB 原始交易，公网节点遭遇垃圾交易时会形成明显内存压力。
	// 这里仅把总容量收紧到 256 MiB，不改变单笔交易大小、交易校验或共识参数；例如平均 10 KiB
	// 的交易仍可暂存约 2.6 万笔，足以覆盖当前单验证者生产链的正常短时流量峰值。
	cfg.Mempool.MaxTxsBytes = 256 * 1024 * 1024

	// 只把成功提交后的固定等待改为 500ms；例如正常单验证者高度会约每 0.5 秒增长一次，
	// 但提案或投票失败时仍由 CometBFT 默认的 propose/prevote/precommit 超时负责退避和恢复。
	cfg.Consensus.TimeoutCommit = chainprofile.TargetTimeoutCommit
	// 必须保留 commit 等待。若设为 true，空块会跳过等待并按机器速度自旋，实际出块时间将失去 500ms 上限节奏。
	cfg.Consensus.SkipTimeoutCommit = false

	return cfg
}

// initAppConfig 用于生成 app.toml 的默认模板和值。
// 本项目接入 Cosmos EVM，因此必须使用 Cosmos EVM 的扩展模板，确保新初始化节点
// 默认包含 [evm] 与 [json-rpc] 配置区块。
func initAppConfig() (string, interface{}) {
	// 先读取 Cosmos SDK 默认配置，再应用 Origins 开发链的默认值。
	srvCfg := serverconfig.DefaultConfig()

	// 开发链固定 minimum-gas-prices=1000000000uor，用于对齐 EVM 侧 1 gwei 口径。
	// 如果留空，节点启动时还需要人工改 app.toml，容易造成本地验收步骤不一致。
	srvCfg.MinGasPrices = "1000000000uor"

	// 500ms 出块下每 10000 块约 5000 秒生成一次 state sync 快照，保持原有墙钟频率；
	// 仅保留最近 2 份避免磁盘无限增长。该默认值只写入新初始化节点，存量节点由容器启动修正逻辑负责收敛。
	srvCfg.StateSync.SnapshotInterval = chainprofile.TargetSnapshotInterval
	srvCfg.StateSync.SnapshotKeepRecent = 2

	// 使用 Cosmos EVM 官方配置模板生成 app.toml 的 [evm] 与 [json-rpc] 区块。
	// 这里覆盖项目固定 EVM chainId，避免新初始化节点沿用上游示例默认值 262144。
	customAppTemplate := serverconfig.DefaultConfigTemplate + cosmosevmconfig.DefaultEVMConfigTemplate
	evmAppConfig := *cosmosevmconfig.DefaultConfig()
	evmAppConfig.Config = *srvCfg
	evmAppConfig.EVM.EVMChainID = app.DefaultEVMChainID

	// 公网 JSON-RPC 不允许通过 personal API 解锁节点账户，并限制最多 500 个并发连接。
	// 例如突发请求超过连接上限时由反向代理或客户端重试，而不是让节点无限创建连接直至耗尽文件描述符。
	evmAppConfig.JSONRPC.AllowInsecureUnlock = false
	evmAppConfig.JSONRPC.MaxOpenConnections = 500

	return customAppTemplate, evmAppConfig
}
