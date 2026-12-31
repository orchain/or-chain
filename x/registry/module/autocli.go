package registry

import (
	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"

	"orchain/x/registry/types"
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
					RpcMethod: "Agent",
					Use:       "agent [agent-id]",
					Short:     "Shows an Agent by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "agent_id"},
					},
				},
				{
					RpcMethod: "Agents",
					Use:       "agents",
					Short:     "Lists Agents",
				},
				{
					RpcMethod: "AgentsByOwner",
					Use:       "agents-by-owner [owner]",
					Short:     "Lists Agents owned by an address",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "owner"},
					},
				},
				{
					RpcMethod: "Workflow",
					Use:       "workflow [workflow-id]",
					Short:     "Shows a Workflow by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "workflow_id"},
					},
				},
				{
					RpcMethod: "Workflows",
					Use:       "workflows",
					Short:     "Lists Workflows",
				},
				{
					RpcMethod: "WorkflowsByOwner",
					Use:       "workflows-by-owner [owner]",
					Short:     "Lists Workflows owned by an address",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "owner"},
					},
				},
			},
		},
		Tx: &autocliv1.ServiceCommandDescriptor{
			Service:              types.Msg_serviceDesc.ServiceName,
			EnhanceCustomCommand: true, // 只有需要启用自定义命令增强时才需要设置。
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{
					RpcMethod: "RegisterAgent",
					Use:       "register-agent [name] [summary] [agent-type] [cover-uri] [price-uor] [metadata-uri] [billing-mode] [base-uor] [input-rate-uor] [output-rate-uor] [token-rate-unit]",
					Short:     "Registers a new Agent",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "name"},
						{ProtoField: "summary"},
						{ProtoField: "agent_type"},
						{ProtoField: "cover_uri"},
						{ProtoField: "price_uor"},
						{ProtoField: "metadata_uri"},
						{ProtoField: "billing_mode"},
						{ProtoField: "base_uor"},
						{ProtoField: "input_token_rate_uor"},
						{ProtoField: "output_token_rate_uor"},
						{ProtoField: "token_rate_unit"},
					},
				},
				{
					RpcMethod: "UpdateAgent",
					Use:       "update-agent [agent-id] [name] [summary] [cover-uri] [price-uor] [status] [metadata-uri] [billing-mode] [base-uor] [input-rate-uor] [output-rate-uor] [token-rate-unit]",
					Short:     "Updates an existing Agent",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "agent_id"},
						{ProtoField: "name"},
						{ProtoField: "summary"},
						{ProtoField: "cover_uri"},
						{ProtoField: "price_uor"},
						{ProtoField: "status"},
						{ProtoField: "metadata_uri"},
						{ProtoField: "billing_mode"},
						{ProtoField: "base_uor"},
						{ProtoField: "input_token_rate_uor"},
						{ProtoField: "output_token_rate_uor"},
						{ProtoField: "token_rate_unit"},
					},
				},
				{
					RpcMethod: "RegisterWorkflow",
					Use:       "register-workflow [name] [summary] [price-uor] [step-count] [metadata-uri]",
					Short:     "Registers a new Workflow",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "name"},
						{ProtoField: "summary"},
						{ProtoField: "price_uor"},
						{ProtoField: "step_count"},
						{ProtoField: "metadata_uri"},
					},
				},
				{
					RpcMethod: "UpdateWorkflow",
					Use:       "update-workflow [workflow-id] [name] [summary] [price-uor] [step-count] [status] [metadata-uri]",
					Short:     "Updates an existing Workflow",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "workflow_id"},
						{ProtoField: "name"},
						{ProtoField: "summary"},
						{ProtoField: "price_uor"},
						{ProtoField: "step_count"},
						{ProtoField: "status"},
						{ProtoField: "metadata_uri"},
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
