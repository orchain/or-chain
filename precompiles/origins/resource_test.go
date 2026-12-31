package origins

import (
	"context"
	"encoding/hex"
	"math/big"
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	resourcetypes "orchain/x/resource/types"
)

// recordingResourceLeaseMsgServer 记录六个 Resource ABI 方法转换后的原生消息。
// 预编译层只做 ABI/地址/金额适配，状态机和价格计算仍由 Resource MsgServer 独占实现。
type recordingResourceLeaseMsgServer struct {
	resourcetypes.UnimplementedMsgServer

	registerMsg  *resourcetypes.MsgRegisterResource
	updateMsg    *resourcetypes.MsgUpdateResource
	createMsg    *resourcetypes.MsgCreateLease
	activateMsg  *resourcetypes.MsgActivateLease
	cancelMsg    *resourcetypes.MsgCancelLease
	terminateMsg *resourcetypes.MsgTerminateLease
	activateResp *resourcetypes.MsgActivateLeaseResponse
}

func (s *recordingResourceLeaseMsgServer) RegisterResource(_ context.Context, msg *resourcetypes.MsgRegisterResource) (*resourcetypes.MsgRegisterResourceResponse, error) {
	s.registerMsg = msg
	return &resourcetypes.MsgRegisterResourceResponse{ResourceId: 11}, nil
}

func (s *recordingResourceLeaseMsgServer) UpdateResource(_ context.Context, msg *resourcetypes.MsgUpdateResource) (*resourcetypes.MsgUpdateResourceResponse, error) {
	s.updateMsg = msg
	return &resourcetypes.MsgUpdateResourceResponse{}, nil
}

func (s *recordingResourceLeaseMsgServer) CreateLease(_ context.Context, msg *resourcetypes.MsgCreateLease) (*resourcetypes.MsgCreateLeaseResponse, error) {
	s.createMsg = msg
	return &resourcetypes.MsgCreateLeaseResponse{LeaseId: 22}, nil
}

func (s *recordingResourceLeaseMsgServer) ActivateLease(_ context.Context, msg *resourcetypes.MsgActivateLease) (*resourcetypes.MsgActivateLeaseResponse, error) {
	s.activateMsg = msg
	if s.activateResp != nil {
		return s.activateResp, nil
	}
	return &resourcetypes.MsgActivateLeaseResponse{StartAt: 100, EndAt: 200}, nil
}

func (s *recordingResourceLeaseMsgServer) CancelLease(_ context.Context, msg *resourcetypes.MsgCancelLease) (*resourcetypes.MsgCancelLeaseResponse, error) {
	s.cancelMsg = msg
	return &resourcetypes.MsgCancelLeaseResponse{RefundedUor: sdk.NewInt64Coin(amount.BaseDenom, 70)}, nil
}

func (s *recordingResourceLeaseMsgServer) TerminateLease(_ context.Context, msg *resourcetypes.MsgTerminateLease) (*resourcetypes.MsgTerminateLeaseResponse, error) {
	s.terminateMsg = msg
	return &resourcetypes.MsgTerminateLeaseResponse{
		PaidOutUor:  sdk.NewInt64Coin(amount.BaseDenom, 70),
		RefundedUor: sdk.NewInt64Coin(amount.BaseDenom, 0),
	}, nil
}

type recordingResourceLeaseKeeper struct {
	resource resourcetypes.ResourceListing
	lease    resourcetypes.LeaseRecord
}

func (k recordingResourceLeaseKeeper) GetResourceListing(context.Context, uint64) (resourcetypes.ResourceListing, error) {
	return k.resource, nil
}

func (k recordingResourceLeaseKeeper) GetLeaseRecord(context.Context, uint64) (resourcetypes.LeaseRecord, error) {
	return k.lease, nil
}

func newResourceTestContract(caller common.Address) *corevm.Contract {
	return corevm.NewContract(caller, ResourceAddress, uint256.NewInt(0), 1_000_000, nil)
}

func TestResourcePrecompileABIAndDispatchMatchDirectPayoutProtocol(t *testing.T) {
	require.Equal(t, "0x0000000000000000000000000000000000000903", ResourceAddress.Hex())

	expectedMethods := map[string]string{
		methodRegisterResource: "registerResource(string,string,string,address,uint256,uint256,uint32)",
		methodUpdateResource:   "updateResource(uint64,string,string,string,address,uint256,uint256,string,uint32)",
		methodCreateLease:      "createLease(uint64,address,string,uint32)",
		methodActivateLease:    "activateLease(uint64)",
		methodCancelLease:      "cancelLease(uint64)",
		methodTerminateLease:   "terminateLease(uint64,string)",
	}
	require.Len(t, ResourceABI.Methods, len(expectedMethods))
	seenSelectors := map[string]struct{}{}
	for name, signature := range expectedMethods {
		method, ok := ResourceABI.Methods[name]
		require.True(t, ok, "Resource ABI 缺少方法 %s", name)
		require.Equal(t, signature, method.Sig)
		require.Equal(t, crypto.Keccak256([]byte(signature))[:4], method.ID)
		selector := hex.EncodeToString(method.ID)
		_, duplicated := seenSelectors[selector]
		require.False(t, duplicated, "Resource ABI selector 冲突: %s", selector)
		seenSelectors[selector] = struct{}{}
	}

	expectedEvents := map[string]string{
		eventResourceRegistered: "ResourceRegistered(address,uint64)",
		eventResourceUpdated:    "ResourceUpdated(address,uint64,string)",
		eventLeaseCreated:       "LeaseCreated(address,uint64,uint64,string,uint32,uint256,uint64)",
		eventLeaseActivated:     "LeaseActivated(address,uint64,address,uint256,uint64,uint64)",
		eventLeaseCancelled:     "LeaseCancelled(address,uint64,string,uint256)",
		eventLeaseTerminated:    "LeaseTerminated(address,uint64,string,uint256,uint256)",
	}
	require.Len(t, ResourceABI.Events, len(expectedEvents))
	for name, signature := range expectedEvents {
		event, ok := ResourceABI.Events[name]
		require.True(t, ok, "Resource ABI 缺少事件 %s", name)
		require.Equal(t, signature, event.Sig)
	}

	precompile := NewResourcePrecompile(addresscodec.NewBech32Codec("origins"), nil, nil)
	require.Len(t, precompile.executors, 6)
	require.Len(t, precompile.activeMethods, 1)
	require.True(t, precompile.activeMethods[methodCreateLease], "createLease 应属于 lessee 用户主动方法")
	for _, method := range []string{
		methodRegisterResource,
		methodUpdateResource,
		methodActivateLease,
		methodCancelLease,
		methodTerminateLease,
	} {
		// 目录管理、激活、取消和异常终止都由唯一官方 Resource Operator 直接执行，
		// 不能被平台账号通用主动交易守卫误判为用户主动授权。
		require.False(t, precompile.activeMethods[method], "%s 应属于官方 Resource Operator 方法", method)
	}

	// 旧通用状态、任意起止时间和分期领取 selector 均不能继续出现在 v5 ABI。
	_, hasLegacyStatusMethod := ResourceABI.Methods["update"+"LeaseStatus"]
	require.False(t, hasLegacyStatusMethod)
	_, hasClaimMethod := ResourceABI.Methods["claim"+"LeaseRevenue"]
	require.False(t, hasClaimMethod)
}

func TestResourcePrecompileHandlersForwardSnapshotsAndEmitDirectPayoutEvents(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	caller := common.HexToAddress("0x1111111111111111111111111111111111111111")
	lessee := common.HexToAddress("0x2222222222222222222222222222222222222222")
	payout := common.HexToAddress("0x3333333333333333333333333333333333333333")
	payoutBech32, err := codec.BytesToString(payout.Bytes())
	require.NoError(t, err)
	server := &recordingResourceLeaseMsgServer{
		activateResp: &resourcetypes.MsgActivateLeaseResponse{
			StartAt:    100,
			EndAt:      200,
			Payee:      payoutBech32,
			PaidOutUor: sdk.NewInt64Coin(amount.BaseDenom, 70),
		},
	}
	keeper := recordingResourceLeaseKeeper{
		resource: resourcetypes.ResourceListing{Status: resourcetypes.ResourceStatusLeased},
		lease: resourcetypes.LeaseRecord{
			LeaseId:            22,
			ResourceId:         9,
			BillingPeriod:      resourcetypes.BillingPeriodYear,
			PeriodCount:        2,
			TotalPriceUor:      sdk.NewInt64Coin(amount.BaseDenom, 70),
			ActivationDeadline: 123,
		},
	}
	precompile := NewResourcePrecompile(codec, server, keeper)
	contract := newResourceTestContract(caller)

	// 2^80 明显超过 uint64，用它锁定 uint256 -> sdkmath.Int 的无损转换。
	monthlyPrice := new(big.Int).Lsh(big.NewInt(1), 80)
	yearlyPrice := new(big.Int).Lsh(big.NewInt(1), 83)
	tests := []struct {
		name       string
		event      string
		call       func(*capturingStateDB) ([]byte, error)
		assertCall func()
	}{
		{
			name:  methodRegisterResource,
			event: eventResourceRegistered,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodRegisterResource]
				return precompile.registerResource(sdk.Context{}, stateDB, contract, &method, []interface{}{
					"GPU", "ap-east", "H100", payout, monthlyPrice, yearlyPrice, uint32(3),
				})
			},
			assertCall: func() {
				require.NotNil(t, server.registerMsg)
				require.Zero(t, server.registerMsg.MonthlyPriceUor.Amount.BigInt().Cmp(monthlyPrice))
				require.Zero(t, server.registerMsg.YearlyPriceUor.Amount.BigInt().Cmp(yearlyPrice))
				require.Equal(t, uint32(3), server.registerMsg.CapacitySlots)
				require.Equal(t, payoutBech32, server.registerMsg.PayoutAddress)
			},
		},
		{
			name:  methodUpdateResource,
			event: eventResourceUpdated,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodUpdateResource]
				return precompile.updateResource(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(9), "GPU", "ap-east", "H100", payout, monthlyPrice, yearlyPrice,
					resourcetypes.ResourceStatusAvailable, uint32(4),
				})
			},
			assertCall: func() {
				require.NotNil(t, server.updateMsg)
				require.Zero(t, server.updateMsg.MonthlyPriceUor.Amount.BigInt().Cmp(monthlyPrice))
				require.Zero(t, server.updateMsg.YearlyPriceUor.Amount.BigInt().Cmp(yearlyPrice))
				require.Equal(t, uint32(4), server.updateMsg.CapacitySlots)
				require.Equal(t, payoutBech32, server.updateMsg.PayoutAddress)
			},
		},
		{
			name:  methodCreateLease,
			event: eventLeaseCreated,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodCreateLease]
				return precompile.createLease(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(9), lessee, resourcetypes.BillingPeriodYear, uint32(2),
				})
			},
			assertCall: func() {
				require.NotNil(t, server.createMsg)
				require.Equal(t, resourcetypes.BillingPeriodYear, server.createMsg.BillingPeriod)
				require.Equal(t, uint32(2), server.createMsg.PeriodCount)
			},
		},
		{
			name:  methodActivateLease,
			event: eventLeaseActivated,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodActivateLease]
				return precompile.activateLease(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(22)})
			},
			assertCall: func() { require.Equal(t, uint64(22), server.activateMsg.LeaseId) },
		},
		{
			name:  methodCancelLease,
			event: eventLeaseCancelled,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodCancelLease]
				return precompile.cancelLease(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(22)})
			},
			assertCall: func() { require.Equal(t, uint64(22), server.cancelMsg.LeaseId) },
		},
		{
			name:  methodTerminateLease,
			event: eventLeaseTerminated,
			call: func(stateDB *capturingStateDB) ([]byte, error) {
				method := ResourceABI.Methods[methodTerminateLease]
				return precompile.terminateLease(sdk.Context{}, stateDB, contract, &method, []interface{}{
					uint64(22), resourcetypes.TerminationReasonProviderFault,
				})
			},
			assertCall: func() {
				require.Equal(t, uint64(22), server.terminateMsg.LeaseId)
				require.Equal(t, resourcetypes.TerminationReasonProviderFault, server.terminateMsg.Reason)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stateDB := &capturingStateDB{}
			output, err := test.call(stateDB)
			require.NoError(t, err)
			require.NotEmpty(t, output)
			test.assertCall()
			require.Len(t, stateDB.logs, 1)
			require.Equal(t, ResourceABI.Events[test.event].ID, stateDB.logs[0].Topics[0])
			// 所有 Resource 成功事件都至少索引调用者和业务主键，便于钱包按账户与 ID 稳定检索 receipt。
			require.GreaterOrEqual(t, len(stateDB.logs[0].Topics), 3)
			if test.name == methodActivateLease {
				values, unpackErr := ResourceABI.Events[test.event].Inputs.NonIndexed().Unpack(stateDB.logs[0].Data)
				require.NoError(t, unpackErr)
				require.Equal(t, payout, values[0])
				require.Zero(t, values[1].(*big.Int).Cmp(big.NewInt(70)))
				require.Equal(t, uint64(100), values[2])
				require.Equal(t, uint64(200), values[3])
			}
		})
	}
}
