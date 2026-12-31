package ortokenomics

import (
	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"

	"orchain/x/ortokenomics/types"
)

// AutoCLIOptions 提供最常用的查询和管理员交易命令。
func (AppModule) AutoCLIOptions() *autocliv1.ModuleOptions {
	return &autocliv1.ModuleOptions{
		Query: &autocliv1.ServiceCommandDescriptor{
			Service: types.Query_serviceDesc.ServiceName,
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{RpcMethod: "Params", Use: "params", Short: "查询 OR Tokenomics 参数"},
				{RpcMethod: "RewardState", Use: "reward-state", Short: "查询年度发行和奖励游标"},
				{RpcMethod: "Admin", Use: "admin", Short: "查询当前及待接任管理员"},
				{RpcMethod: "ScheduledExit", Use: "scheduled-exit [validator]", Short: "查询 Validator 预约退出", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "validator_address"}}},
			},
		},
		Tx: &autocliv1.ServiceCommandDescriptor{Service: types.Msg_serviceDesc.ServiceName},
	}
}
