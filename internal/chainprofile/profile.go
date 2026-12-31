// Package chainprofile 集中定义 Origins Chain 的生产链节奏与业务时间参数。
//
// 所有依赖“每块耗时”的创世参数和节点配置都必须从这里取值；业务超时则直接使用秒，
// 避免不同初始化路径各自维护常量，或因实际出块速度变化造成业务时间语义漂移。
package chainprofile

import "time"

const (
	// TargetTimeoutCommit 是 CometBFT 在成功提交一块后等待下一高度的目标时间。
	// 500ms 是本次生产链升级的共识节奏；保留等待机制可避免空块时无节制自旋。
	TargetTimeoutCommit = 500 * time.Millisecond

	// TargetPeerGossipSleep 是共识 reactor 在当前没有消息可发时再次检查 peer 队列的退避时间。
	// 三验证者位于同一低延迟 Docker 网络；10ms 可消除默认 100ms 在 propose/prevote/precommit 三阶段累积的固定等待，
	// 同时保留非零退避，避免空队列忙轮询持续占满 CPU。
	TargetPeerGossipSleep = 10 * time.Millisecond

	// TargetP2PFlushThrottle 是 CometBFT 把已排队共识消息刷新到连接的最长等待。
	// 默认 100ms 会在 proposal/prevote/precommit 传播中叠加；同机房三验证者网络使用 10ms，
	// 既避免每条消息立即 flush 的系统调用放大，也不会让传输节流掩盖 500ms commit 目标。
	TargetP2PFlushThrottle = 10 * time.Millisecond

	// TargetSnapshotInterval 将原先约 5,000 秒一次的快照频率换算到 500ms 出块节奏。
	TargetSnapshotInterval uint64 = 10_000

	// TargetBlocksPerYear 按 365.25 天和每块 500ms 计算，保持 mint 模块年化通胀语义准确。
	TargetBlocksPerYear uint64 = 63_115_200

	// TargetSignedBlocksWindow 把原先 100 块、每块约 5 秒的签名窗口等比例放大十倍。
	TargetSignedBlocksWindow int64 = 1_000

	// TargetEvidenceMaxAgeNumBlocks 保持双签证据按区块数计算的有效期约为原来的 500,000 秒。
	TargetEvidenceMaxAgeNumBlocks int64 = 1_000_000

	// TargetRunTimeoutSeconds 是 Run 从创建到自动失败的默认自然时间，单位为秒。
	// 18,000 秒即 5 小时，不依赖实际出块速度是否稳定在 500ms。
	TargetRunTimeoutSeconds uint64 = 18_000

	// TargetBaseFeeChangeDenominator 把每块基础费率最大变化幅度缩小十倍，
	// 从而使单位墙钟时间内的 EIP-1559 调价速度接近原 5 秒出块配置。
	TargetBaseFeeChangeDenominator uint32 = 80
)
