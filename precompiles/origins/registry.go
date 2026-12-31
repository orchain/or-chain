package origins

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"

	registrytypes "orchain/x/registry/types"
)

func (p Precompile) registerAgent(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Registry == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: registry msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	price, err := uorCoinAt(args, 4, "priceUor")
	if err != nil {
		return nil, err
	}
	base, err := uorCoinAt(args, 7, "baseUor")
	if err != nil {
		return nil, err
	}
	inputRate, err := uorCoinAt(args, 8, "inputTokenRateUor")
	if err != nil {
		return nil, err
	}
	outputRate, err := uorCoinAt(args, 9, "outputTokenRateUor")
	if err != nil {
		return nil, err
	}
	// signer 字段统一从 EVM msg.sender 映射，不允许前端重复传 creator，避免签名人与业务 owner 不一致。
	// billing 相关字段完整透传到原生 MsgServer；全局授权替代了 Agent 级最大预算。
	resp, err := p.keepers.Registry.RegisterAgent(ctx, &registrytypes.MsgRegisterAgent{
		Creator:            creator,
		Name:               args[0].(string),
		Summary:            args[1].(string),
		AgentType:          args[2].(string),
		CoverUri:           args[3].(string),
		PriceUor:           price,
		MetadataUri:        args[5].(string),
		BillingMode:        args[6].(string),
		BaseUor:            base,
		InputTokenRateUor:  inputRate,
		OutputTokenRateUor: outputRate,
		TokenRateUnit:      args[10].(uint64),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodRegisterAgent); err != nil {
		return nil, err
	}

	if err := p.emitEvent(ctx, stateDB, eventAgentRegistered, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(resp.AgentId),
	}); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(resp.AgentId)
}

func (p Precompile) updateAgent(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Registry == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: registry msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	status := args[5].(string)
	price, err := uorCoinAt(args, 4, "priceUor")
	if err != nil {
		return nil, err
	}
	base, err := uorCoinAt(args, 8, "baseUor")
	if err != nil {
		return nil, err
	}
	inputRate, err := uorCoinAt(args, 9, "inputTokenRateUor")
	if err != nil {
		return nil, err
	}
	outputRate, err := uorCoinAt(args, 10, "outputTokenRateUor")
	if err != nil {
		return nil, err
	}
	// 更新路径仍复用 MsgUpdateAgent 的 owner 与计费校验，precompile 不维护第二套规则。
	resp, err := p.keepers.Registry.UpdateAgent(ctx, &registrytypes.MsgUpdateAgent{
		Creator:            creator,
		AgentId:            args[0].(uint64),
		Name:               args[1].(string),
		Summary:            args[2].(string),
		CoverUri:           args[3].(string),
		PriceUor:           price,
		Status:             status,
		MetadataUri:        args[6].(string),
		BillingMode:        args[7].(string),
		BaseUor:            base,
		InputTokenRateUor:  inputRate,
		OutputTokenRateUor: outputRate,
		TokenRateUnit:      args[11].(uint64),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodUpdateAgent); err != nil {
		// 空 Update 响应虽然没有业务字段，仍是 gRPC 成功契约的一部分；nil 不能触发成功事件。
		return nil, err
	}

	if err := p.emitEvent(ctx, stateDB, eventAgentUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, status); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) registerWorkflow(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Registry == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: registry msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	price, err := uorCoinAt(args, 2, "priceUor")
	if err != nil {
		return nil, err
	}

	// Workflow 与 Agent 共用 registry 模块，但 price_uor 表示整条流程运行成本。
	resp, err := p.keepers.Registry.RegisterWorkflow(ctx, &registrytypes.MsgRegisterWorkflow{
		Creator:     creator,
		Name:        args[0].(string),
		Summary:     args[1].(string),
		PriceUor:    price,
		StepCount:   args[3].(uint32),
		MetadataUri: args[4].(string),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodRegisterWorkflow); err != nil {
		return nil, err
	}

	if err := p.emitEvent(ctx, stateDB, eventWorkflowRegistered, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(resp.WorkflowId),
	}); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(resp.WorkflowId)
}

func (p Precompile) updateWorkflow(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Registry == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: registry msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	status := args[5].(string)
	price, err := uorCoinAt(args, 3, "priceUor")
	if err != nil {
		return nil, err
	}

	// owner 权限、状态值和字段长度仍由原生 MsgServer 校验，precompile 不额外维护一份规则。
	resp, err := p.keepers.Registry.UpdateWorkflow(ctx, &registrytypes.MsgUpdateWorkflow{
		Creator:     creator,
		WorkflowId:  args[0].(uint64),
		Name:        args[1].(string),
		Summary:     args[2].(string),
		PriceUor:    price,
		StepCount:   args[4].(uint32),
		Status:      status,
		MetadataUri: args[6].(string),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodUpdateWorkflow); err != nil {
		// 必须先确认原生写路径返回了有效响应，再对 EVM 世界宣告 Workflow 更新成功。
		return nil, err
	}

	if err := p.emitEvent(ctx, stateDB, eventWorkflowUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, status); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}
