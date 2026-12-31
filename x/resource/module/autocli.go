package resource

import (
	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"

	"orchain/x/resource/types"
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
					RpcMethod: "Resource",
					Use:       "resource [resource-id]",
					Short:     "Shows a resource by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "resource_id"},
					},
				},
				{
					RpcMethod: "Resources",
					Use:       "resources",
					Short:     "Lists resources",
				},
				{
					RpcMethod: "Lease",
					Use:       "lease [lease-id]",
					Short:     "Shows a lease by id",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "lease_id"},
					},
				},
				{
					RpcMethod: "Leases",
					Use:       "leases",
					Short:     "Lists leases",
				},
			},
		},
		Tx: &autocliv1.ServiceCommandDescriptor{
			Service:              types.Msg_serviceDesc.ServiceName,
			EnhanceCustomCommand: true, // 只有需要启用自定义命令增强时才需要设置。
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{
					RpcMethod: "RegisterResource",
					Use:       "register-resource [name] [region] [spec-summary] [payout-address] [capacity-slots] [monthly-price-uor] [yearly-price-uor]",
					Short:     "Registers a resource listing",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "name"},
						{ProtoField: "region"},
						{ProtoField: "spec_summary"},
						{ProtoField: "payout_address"},
						{ProtoField: "capacity_slots"},
						{ProtoField: "monthly_price_uor"},
						{ProtoField: "yearly_price_uor"},
					},
				},
				{
					RpcMethod: "UpdateResource",
					Use:       "update-resource [resource-id] [name] [region] [spec-summary] [payout-address] [status] [capacity-slots] [monthly-price-uor] [yearly-price-uor]",
					Short:     "Updates a resource listing",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "resource_id"},
						{ProtoField: "name"},
						{ProtoField: "region"},
						{ProtoField: "spec_summary"},
						{ProtoField: "payout_address"},
						{ProtoField: "status"},
						{ProtoField: "capacity_slots"},
						{ProtoField: "monthly_price_uor"},
						{ProtoField: "yearly_price_uor"},
					},
				},
				{
					RpcMethod: "CreateLease",
					Use:       "create-lease [resource-id] [lessee] [billing-period] [period-count]",
					Short:     "Creates a resource lease",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "resource_id"},
						{ProtoField: "lessee"},
						{ProtoField: "billing_period"},
						{ProtoField: "period_count"},
					},
				},
				{
					RpcMethod: "ActivateLease",
					Use:       "activate-lease [lease-id]",
					Short:     "Activates a created lease as the default resource operator",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "lease_id"},
					},
				},
				{
					RpcMethod: "CancelLease",
					Use:       "cancel-lease [lease-id]",
					Short:     "Cancels a created lease as its lessee",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "lease_id"},
					},
				},
				{
					RpcMethod: "TerminateLease",
					Use:       "terminate-lease [lease-id] [reason]",
					Short:     "Terminates a lease as the default resource operator",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{
						{ProtoField: "lease_id"},
						{ProtoField: "reason"},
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
