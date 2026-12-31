package run

import (
	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"

	"orchain/x/run/types"
)

// AutoCLIOptions 实现 autocli.HasAutoCLIConfig 接口，用于生成模块 CLI 命令。
func (am AppModule) AutoCLIOptions() *autocliv1.ModuleOptions {
	return &autocliv1.ModuleOptions{
		Query: &autocliv1.ServiceCommandDescriptor{
			Service: types.Query_serviceDesc.ServiceName,
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{
					RpcMethod: "Params",
					Use:       "params",
					Short:     "Shows the parameters of the module",
				},
				{
					RpcMethod: "Run",
					Use:       "run [run-id]",
					Short:     "Shows a Run by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_id"},
					},
				},
				{
					RpcMethod: "RunsByCreator",
					Use:       "runs-by-creator [creator]",
					Short:     "Lists Runs created by an address",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "creator"},
					},
				},
				{
					RpcMethod: "RunsByTarget",
					Use:       "runs-by-target [run-type] [target-id]",
					Short:     "Lists Runs for an Agent or Workflow target",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_type"},
						{ProtoField: "target_id"},
					},
				},
				{
					RpcMethod: "RecentRuns",
					Use:       "recent-runs",
					Short:     "Lists recent Runs",
				},
				{
					RpcMethod: "RunsByOperator",
					Use:       "runs-by-operator [operator]",
					Short:     "Lists Runs last updated by an operator",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "operator"},
					},
				},
				{
					RpcMethod: "RunAuthorizationByOwner",
					Use:       "authorization-by-owner [owner]",
					Short:     "Shows the current global Run authorization for an owner",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "owner"},
					},
				},
				{
					RpcMethod: "RunAuthorizationByID",
					Use:       "authorization-by-id [authorization-id]",
					Short:     "Shows a current or historical global Run authorization by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "authorization_id"},
					},
				},
				{
					RpcMethod: "RunAuthorizationCharges",
					Use:       "authorization-charges [authorization-id]",
					Short:     "Lists direct OR charges recorded under an authorization",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "authorization_id"},
					},
				},
				{
					RpcMethod: "RunCharges",
					Use:       "run-charges [run-id]",
					Short:     "Lists direct OR charges recorded for a Run",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_id"},
					},
				},
			},
		},
		Tx: &autocliv1.ServiceCommandDescriptor{
			Service:              types.Msg_serviceDesc.ServiceName,
			EnhanceCustomCommand: true, // 只有需要启用自定义命令增强时才需要设置。
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{
					RpcMethod: "CreateAgentRun",
					Use:       "create-agent-run [agent-id] [input-hash] [input-uri]",
					Short:     "Creates an Agent Run",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "agent_id"},
						{ProtoField: "input_hash"},
						{ProtoField: "input_uri"},
					},
				},
				{
					// 代建命令只负责提交明确的 Operator 消息；用户开关、授权状态和余额仍由 Keeper 强制校验。
					RpcMethod: "CreateAgentRunFor",
					Use:       "create-agent-run-for [creator] [agent-id] [input-hash] [input-uri]",
					Short:     "Creates an Agent Run for a user who enabled platform creation",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "creator"},
						{ProtoField: "agent_id"},
						{ProtoField: "input_hash"},
						{ProtoField: "input_uri"},
					},
				},
				{
					RpcMethod: "CreateWorkflowRun",
					Use:       "create-workflow-run [workflow-id] [input-hash] [input-uri]",
					Short:     "Creates a Workflow Run",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "workflow_id"},
						{ProtoField: "input_hash"},
						{ProtoField: "input_uri"},
					},
				},
				{
					RpcMethod: "CreateRunAuthorization",
					Use:       "create-run-authorization [spend-limit-uor] [expires-at] [allow-platform-run-creation]",
					Short:     "Creates a global OR spending authorization shared by all Runs",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "spend_limit_uor"},
						{ProtoField: "expires_at"},
						{ProtoField: "allow_platform_run_creation"},
					},
				},
				{
					RpcMethod: "UpdateRunAuthorization",
					Use:       "update-run-authorization [authorization-id] [spend-limit-uor] [expires-at]",
					Short:     "Updates the limit and expiry of the current Run authorization",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "authorization_id"},
						{ProtoField: "spend_limit_uor"},
						{ProtoField: "expires_at"},
					},
				},
				{
					// 代建权限使用独立交易，避免切换前端开关时携带旧额度或旧有效期覆盖用户刚提交的授权更新。
					RpcMethod: "SetPlatformRunCreation",
					Use:       "set-platform-run-creation [authorization-id] [allowed]",
					Short:     "Enables or disables platform Agent Run creation for the current authorization",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "authorization_id"},
						{ProtoField: "allowed"},
					},
				},
				{
					RpcMethod: "RevokeRunAuthorization",
					Use:       "revoke-run-authorization [authorization-id]",
					Short:     "Permanently revokes the current Run authorization",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "authorization_id"},
					},
				},
				{
					RpcMethod: "UpdateRunStatus",
					Use:       "update-run-status [run-id] [status]",
					Short:     "Updates Run status as the default operator",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_id"},
						{ProtoField: "status"},
					},
				},
				{
					RpcMethod: "RecordRunUsage",
					Use:       "record-run-usage [run-id] [usage-sequence] [cumulative-input-tokens] [cumulative-output-tokens] [result-hash]",
					Short:     "Records cumulative token usage and charges its deterministic delta",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_id"},
						{ProtoField: "usage_sequence"},
						{ProtoField: "cumulative_input_tokens"},
						{ProtoField: "cumulative_output_tokens"},
						{ProtoField: "result_hash"},
					},
				},
				{
					RpcMethod: "CompleteRunResult",
					Use:       "complete-run-result [run-id] [result-uri] [result-hash] [usage-sequence] [cumulative-input-tokens] [cumulative-output-tokens]",
					Short:     "Atomically completes a Run and charges any final deterministic delta",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "run_id"},
						{ProtoField: "result_uri"},
						{ProtoField: "result_hash"},
						{ProtoField: "usage_sequence"},
						{ProtoField: "cumulative_input_tokens"},
						{ProtoField: "cumulative_output_tokens"},
					},
				},
				{
					RpcMethod: "UpdateParams",
					Skip:      true, // 因为该命令受 authority 权限控制，所以在 AutoCLI 中跳过。
				},
			},
		},
	}
}
