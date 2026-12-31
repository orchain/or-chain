package types

const (
	// GasRewardThresholdUor 固定超级节点 Gas 奖励门槛：102,400,000 OR × 10^18。
	// 门槛使用节点总有效质押（Owner 自质押 + 用户委托），不能复用开放公众委托的自质押门槛。
	// 金额超过 int64，必须保留十进制整数文本，禁止使用浮点数参与共识计算。
	GasRewardThresholdUor = "102400000000000000000000000"
)
