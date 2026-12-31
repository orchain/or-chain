package origins

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"

	resourcetypes "orchain/x/resource/types"
)

func (p Precompile) registerResource(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	payoutAddress, err := p.evmAddressToBech32(args[3].(common.Address))
	if err != nil {
		return nil, err
	}
	// 包月价和包年价分别从 ABI uint256 转成 sdk.Coin(uor)，全程保留任意精度整数。
	monthlyPriceUor, err := uorCoinAt(args, 4, "monthlyPriceUor")
	if err != nil {
		return nil, err
	}
	yearlyPriceUor, err := uorCoinAt(args, 5, "yearlyPriceUor")
	if err != nil {
		return nil, err
	}

	resp, err := p.keepers.Resource.RegisterResource(ctx, &resourcetypes.MsgRegisterResource{
		Creator:         creator,
		Name:            args[0].(string),
		Region:          args[1].(string),
		SpecSummary:     args[2].(string),
		PayoutAddress:   payoutAddress,
		MonthlyPriceUor: monthlyPriceUor,
		YearlyPriceUor:  yearlyPriceUor,
		CapacitySlots:   args[6].(uint32),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodRegisterResource); err != nil {
		// Resource ID 来自原生响应；nil 必须转为内部错误，不能解引用后让 ABCI/EVM 执行 panic。
		return nil, err
	}

	if err := p.emitEvent(ctx, stateDB, eventResourceRegistered, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(resp.ResourceId),
	}); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(resp.ResourceId)
}

func (p Precompile) updateResource(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	payoutAddress, err := p.evmAddressToBech32(args[4].(common.Address))
	if err != nil {
		return nil, err
	}
	// Solidity uint256 输入直接转为 sdk.Coin(uor)，不经过字符串业务字段或 uint64。
	monthlyPriceUor, err := uorCoinAt(args, 5, "monthlyPriceUor")
	if err != nil {
		return nil, err
	}
	yearlyPriceUor, err := uorCoinAt(args, 6, "yearlyPriceUor")
	if err != nil {
		return nil, err
	}
	status := args[7].(string)
	if p.keepers.ResourceKeeper == nil {
		// updateResource 的 EVM log 必须使用 keeper 读取最终派生状态；
		// ResourceKeeper 缺失时先失败，避免原生状态已经写入后才发现无法补全日志。
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource keeper is nil")
	}

	resp, err := p.keepers.Resource.UpdateResource(ctx, &resourcetypes.MsgUpdateResource{
		Creator:         creator,
		ResourceId:      args[0].(uint64),
		Name:            args[1].(string),
		Region:          args[2].(string),
		SpecSummary:     args[3].(string),
		PayoutAddress:   payoutAddress,
		MonthlyPriceUor: monthlyPriceUor,
		YearlyPriceUor:  yearlyPriceUor,
		Status:          status,
		CapacitySlots:   args[8].(uint32),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodUpdateResource); err != nil {
		// 响应无业务字段也必须非 nil；失败时禁止继续读 Keeper 并生成 ResourceUpdated 日志。
		return nil, err
	}
	resource, err := p.keepers.ResourceKeeper.GetResourceListing(ctx, args[0].(uint64))
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitEvent(ctx, stateDB, eventResourceUpdated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, resource.Status); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) createLease(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}

	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	lessee, err := p.evmAddressToBech32(args[1].(common.Address))
	if err != nil {
		return nil, err
	}
	if p.keepers.ResourceKeeper == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource keeper is nil")
	}

	resp, err := p.keepers.Resource.CreateLease(ctx, &resourcetypes.MsgCreateLease{
		Creator:       creator,
		ResourceId:    args[0].(uint64),
		Lessee:        lessee,
		BillingPeriod: args[2].(string),
		PeriodCount:   args[3].(uint32),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodCreateLease); err != nil {
		// Lease ID 只能从有效响应读取，nil 响应不能被包装成 ID=0 的伪成功。
		return nil, err
	}
	lease, err := p.keepers.ResourceKeeper.GetLeaseRecord(ctx, resp.LeaseId)
	if err != nil {
		return nil, normalizeError(err)
	}

	if err := p.emitEvent(ctx, stateDB, eventLeaseCreated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(resp.LeaseId),
		uint64Topic(args[0].(uint64)),
	}, lease.BillingPeriod, lease.PeriodCount, lease.TotalPriceUor.Amount.BigInt(), uint64(lease.ActivationDeadline)); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(resp.LeaseId)
}

func (p Precompile) activateLease(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}

	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	resp, err := p.keepers.Resource.ActivateLease(ctx, &resourcetypes.MsgActivateLease{
		Operator: operator,
		LeaseId:  args[0].(uint64),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodActivateLease); err != nil {
		return nil, err
	}
	payeeAddress, err := p.bech32ToEVMAddress(resp.Payee)
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := p.emitEvent(ctx, stateDB, eventLeaseActivated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, payeeAddress, resp.PaidOutUor.Amount.BigInt(), uint64(resp.StartAt), uint64(resp.EndAt)); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) cancelLease(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}
	creator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	resp, err := p.keepers.Resource.CancelLease(ctx, &resourcetypes.MsgCancelLease{
		Creator: creator,
		LeaseId: args[0].(uint64),
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodCancelLease); err != nil {
		return nil, err
	}
	if err := p.emitEvent(ctx, stateDB, eventLeaseCancelled, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, resourcetypes.TerminationReasonLesseeCancelled, resp.RefundedUor.Amount.BigInt()); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}

func (p Precompile) terminateLease(ctx sdk.Context, stateDB vm.StateDB, contract *vm.Contract, method *abi.Method, args []interface{}) ([]byte, error) {
	if p.keepers.Resource == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: resource msg server is nil")
	}
	operator, err := p.callerBech32(contract)
	if err != nil {
		return nil, err
	}
	reason := args[1].(string)
	resp, err := p.keepers.Resource.TerminateLease(ctx, &resourcetypes.MsgTerminateLease{
		Operator: operator,
		LeaseId:  args[0].(uint64),
		Reason:   reason,
	})
	if err != nil {
		return nil, normalizeError(err)
	}
	if err := requireNativeMsgResponse(resp, methodTerminateLease); err != nil {
		return nil, err
	}
	if err := p.emitEvent(ctx, stateDB, eventLeaseTerminated, []common.Hash{
		addressTopic(contract.Caller()),
		uint64Topic(args[0].(uint64)),
	}, reason, resp.PaidOutUor.Amount.BigInt(), resp.RefundedUor.Amount.BigInt()); err != nil {
		return nil, err
	}
	return method.Outputs.Pack(true)
}
