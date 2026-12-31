package origins

import (
	"context"
	"math/big"
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
)

func TestRegistryPrecompileABIAndFixedAddressMatchRequirement(t *testing.T) {
	require.Equal(t, "0x0000000000000000000000000000000000000900", RegistryAddress.Hex())

	expectedMethods := map[string]string{
		methodRegisterAgent:    "registerAgent(string,string,string,string,uint256,string,string,uint256,uint256,uint256,uint64)",
		methodUpdateAgent:      "updateAgent(uint64,string,string,string,uint256,string,string,string,uint256,uint256,uint256,uint64)",
		methodRegisterWorkflow: "registerWorkflow(string,string,uint256,uint32,string)",
		methodUpdateWorkflow:   "updateWorkflow(uint64,string,string,uint256,uint32,string,string)",
	}
	require.Len(t, RegistryABI.Methods, len(expectedMethods))
	for name, signature := range expectedMethods {
		method, ok := RegistryABI.Methods[name]
		require.True(t, ok, "missing Registry ABI method %s", name)
		// 方法签名决定 4-byte selector；uint256 OR 金额、uint64/uint32 业务字段的任何收窄都会直接破坏已发布前端。
		require.Equal(t, signature, method.Sig)
		require.Equal(t, "nonpayable", string(method.StateMutability))
	}

	expectedEvents := map[string]string{
		eventAgentRegistered:    "AgentRegistered(address,uint64)",
		eventAgentUpdated:       "AgentUpdated(address,uint64,string)",
		eventWorkflowRegistered: "WorkflowRegistered(address,uint64)",
		eventWorkflowUpdated:    "WorkflowUpdated(address,uint64,string)",
	}
	require.Len(t, RegistryABI.Events, len(expectedEvents))
	for name, signature := range expectedEvents {
		event, ok := RegistryABI.Events[name]
		require.True(t, ok, "missing Registry ABI event %s", name)
		require.Equal(t, signature, event.Sig)
		// Registry 四个事件都固定把 creator 和主键放入 topics，状态只放在 update 事件 data 中。
		require.True(t, event.Inputs[0].Indexed)
		require.True(t, event.Inputs[1].Indexed)
		if len(event.Inputs) == 3 {
			require.False(t, event.Inputs[2].Indexed)
			require.Equal(t, "status", event.Inputs[2].Name)
		}
	}
}

func TestRegistryPrecompileRegisterAgentMapsFullTokenBillingAndEvent(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	server := &capturingRegistryMsgServer{registerAgentResponse: &registrytypes.MsgRegisterAgentResponse{AgentId: 42}}
	precompile := NewRegistryPrecompile(codec, server)
	method := precompile.abi.Methods[methodRegisterAgent]
	caller := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")
	contract := newRegistryTestContract(caller)
	stateDB := &capturingStateDB{}
	price := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 200), big.NewInt(25))
	base := big.NewInt(3)
	inputRate := big.NewInt(5)
	outputRate := big.NewInt(7)

	output, err := precompile.registerAgent(emptySDKContextForPrecompileTest(), stateDB, contract, &method, []interface{}{
		"Token Agent", "summary", "text", "ipfs://cover", price, "ipfs://metadata", "token",
		base, inputRate, outputRate, uint64(1_000),
	})

	require.NoError(t, err)
	require.NotNil(t, server.registerAgentMsg)
	expectedCreator, err := codec.BytesToString(caller.Bytes())
	require.NoError(t, err)
	msg := server.registerAgentMsg
	require.Equal(t, expectedCreator, msg.Creator)
	require.Equal(t, "Token Agent", msg.Name)
	require.Equal(t, "summary", msg.Summary)
	require.Equal(t, "text", msg.AgentType)
	require.Equal(t, "ipfs://cover", msg.CoverUri)
	require.Equal(t, "ipfs://metadata", msg.MetadataUri)
	require.Equal(t, "token", msg.BillingMode)
	require.Equal(t, uint64(1_000), msg.TokenRateUnit)
	requireUORAmount(t, msg.PriceUor, price)
	requireUORAmount(t, msg.BaseUor, base)
	requireUORAmount(t, msg.InputTokenRateUor, inputRate)
	requireUORAmount(t, msg.OutputTokenRateUor, outputRate)
	requireRegistryMethodOutput(t, method, output, uint64(42))
	// 成功响应的 EVM log 必须使用 0x caller 与新 Agent ID，而原生 Msg 中是同一 bytes 对应的 Bech32 creator。
	requireRegistryEventLog(t, stateDB, precompile, eventAgentRegistered, caller, 42, "")
}

func TestRegistryPrecompileUpdateAgentMapsFullTokenBillingAndEvent(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	server := &capturingRegistryMsgServer{}
	precompile := NewRegistryPrecompile(codec, server)
	method := precompile.abi.Methods[methodUpdateAgent]
	caller := common.HexToAddress("0x234567890abcdef1234567890abcdef123456789")
	contract := newRegistryTestContract(caller)
	stateDB := &capturingStateDB{}
	price := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 192), big.NewInt(11))
	base := big.NewInt(2)
	inputRate := big.NewInt(4)
	outputRate := big.NewInt(8)

	output, err := precompile.updateAgent(emptySDKContextForPrecompileTest(), stateDB, contract, &method, []interface{}{
		uint64(73), "Updated Agent", "updated summary", "ipfs://updated-cover", price, registrytypes.RegistryStatusPaused,
		"ipfs://updated-metadata", "token", base, inputRate, outputRate, uint64(10_000),
	})

	require.NoError(t, err)
	require.NotNil(t, server.updateAgentMsg)
	expectedCreator, err := codec.BytesToString(caller.Bytes())
	require.NoError(t, err)
	msg := server.updateAgentMsg
	require.Equal(t, expectedCreator, msg.Creator)
	require.Equal(t, uint64(73), msg.AgentId)
	require.Equal(t, "Updated Agent", msg.Name)
	require.Equal(t, "updated summary", msg.Summary)
	require.Equal(t, "ipfs://updated-cover", msg.CoverUri)
	require.Equal(t, "ipfs://updated-metadata", msg.MetadataUri)
	require.Equal(t, registrytypes.RegistryStatusPaused, msg.Status)
	require.Equal(t, "token", msg.BillingMode)
	require.Equal(t, uint64(10_000), msg.TokenRateUnit)
	requireUORAmount(t, msg.PriceUor, price)
	requireUORAmount(t, msg.BaseUor, base)
	requireUORAmount(t, msg.InputTokenRateUor, inputRate)
	requireUORAmount(t, msg.OutputTokenRateUor, outputRate)
	requireRegistryMethodOutput(t, method, output, true)
	requireRegistryEventLog(t, stateDB, precompile, eventAgentUpdated, caller, 73, registrytypes.RegistryStatusPaused)
}

func TestRegistryPrecompileWorkflowMethodsMapMessagesAndEvents(t *testing.T) {
	t.Run("register", func(t *testing.T) {
		codec := addresscodec.NewBech32Codec("origins")
		server := &capturingRegistryMsgServer{registerWorkflowResult: &registrytypes.MsgRegisterWorkflowResponse{WorkflowId: 88}}
		precompile := NewRegistryPrecompile(codec, server)
		method := precompile.abi.Methods[methodRegisterWorkflow]
		caller := common.HexToAddress("0x34567890abcdef1234567890abcdef1234567890")
		stateDB := &capturingStateDB{}
		price := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 190), big.NewInt(60))

		output, err := precompile.registerWorkflow(emptySDKContextForPrecompileTest(), stateDB, newRegistryTestContract(caller), &method, []interface{}{
			"Workflow", "workflow summary", price, uint32(4), "ipfs://workflow-metadata",
		})

		require.NoError(t, err)
		require.NotNil(t, server.registerWorkflowMsg)
		expectedCreator, err := codec.BytesToString(caller.Bytes())
		require.NoError(t, err)
		msg := server.registerWorkflowMsg
		require.Equal(t, expectedCreator, msg.Creator)
		require.Equal(t, "Workflow", msg.Name)
		require.Equal(t, "workflow summary", msg.Summary)
		require.Equal(t, uint32(4), msg.StepCount)
		require.Equal(t, "ipfs://workflow-metadata", msg.MetadataUri)
		requireUORAmount(t, msg.PriceUor, price)
		requireRegistryMethodOutput(t, method, output, uint64(88))
		requireRegistryEventLog(t, stateDB, precompile, eventWorkflowRegistered, caller, 88, "")
	})

	t.Run("update", func(t *testing.T) {
		codec := addresscodec.NewBech32Codec("origins")
		server := &capturingRegistryMsgServer{}
		precompile := NewRegistryPrecompile(codec, server)
		method := precompile.abi.Methods[methodUpdateWorkflow]
		caller := common.HexToAddress("0x4567890abcdef1234567890abcdef12345678901")
		stateDB := &capturingStateDB{}
		price := new(big.Int).Lsh(big.NewInt(1), 210)

		output, err := precompile.updateWorkflow(emptySDKContextForPrecompileTest(), stateDB, newRegistryTestContract(caller), &method, []interface{}{
			uint64(99), "Updated Workflow", "updated summary", price, uint32(6), registrytypes.RegistryStatusDisabled, "ipfs://updated-metadata",
		})

		require.NoError(t, err)
		require.NotNil(t, server.updateWorkflowMsg)
		expectedCreator, err := codec.BytesToString(caller.Bytes())
		require.NoError(t, err)
		msg := server.updateWorkflowMsg
		require.Equal(t, expectedCreator, msg.Creator)
		require.Equal(t, uint64(99), msg.WorkflowId)
		require.Equal(t, "Updated Workflow", msg.Name)
		require.Equal(t, "updated summary", msg.Summary)
		require.Equal(t, uint32(6), msg.StepCount)
		require.Equal(t, registrytypes.RegistryStatusDisabled, msg.Status)
		require.Equal(t, "ipfs://updated-metadata", msg.MetadataUri)
		requireUORAmount(t, msg.PriceUor, price)
		requireRegistryMethodOutput(t, method, output, true)
		requireRegistryEventLog(t, stateDB, precompile, eventWorkflowUpdated, caller, 99, registrytypes.RegistryStatusDisabled)
	})
}

func TestRegistryPrecompileRegisterMethodsRejectNilNativeResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*Precompile, *corevm.Contract) error
	}{
		{
			name: "register agent",
			call: func(precompile *Precompile, contract *corevm.Contract) error {
				method := precompile.abi.Methods[methodRegisterAgent]
				_, err := precompile.registerAgent(emptySDKContextForPrecompileTest(), &capturingStateDB{}, contract, &method, []interface{}{
					"Agent", "summary", "text", "ipfs://cover", big.NewInt(25), "ipfs://metadata", "fixed",
					big.NewInt(0), big.NewInt(0), big.NewInt(0), uint64(0),
				})
				return err
			},
		},
		{
			name: "register workflow",
			call: func(precompile *Precompile, contract *corevm.Contract) error {
				method := precompile.abi.Methods[methodRegisterWorkflow]
				_, err := precompile.registerWorkflow(emptySDKContextForPrecompileTest(), &capturingStateDB{}, contract, &method, []interface{}{
					"Workflow", "summary", big.NewInt(60), uint32(2), "ipfs://metadata",
				})
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &capturingRegistryMsgServer{}
			precompile := NewRegistryPrecompile(addresscodec.NewBech32Codec("origins"), server)
			contract := newRegistryTestContract(common.HexToAddress("0x1111111111111111111111111111111111111111"))
			var err error

			// MsgServer 中间件若违反接口约定返回 (nil, nil)，precompile 也不能 nil dereference 导致 EVM/ABC I 执行 panic。
			require.NotPanics(t, func() {
				err = tc.call(precompile, contract)
			})
			require.ErrorContains(t, err, "ORIGIN_INTERNAL_ERROR")
		})
	}
}

// capturingRegistryMsgServer 保留 precompile 构造的原生 Msg，便于逐字段验证 ABI 适配，不复制 keeper 业务规则。
type capturingRegistryMsgServer struct {
	registrytypes.UnimplementedMsgServer
	registerAgentMsg       *registrytypes.MsgRegisterAgent
	updateAgentMsg         *registrytypes.MsgUpdateAgent
	registerWorkflowMsg    *registrytypes.MsgRegisterWorkflow
	updateWorkflowMsg      *registrytypes.MsgUpdateWorkflow
	registerAgentResponse  *registrytypes.MsgRegisterAgentResponse
	registerWorkflowResult *registrytypes.MsgRegisterWorkflowResponse
}

func (s *capturingRegistryMsgServer) RegisterAgent(_ context.Context, msg *registrytypes.MsgRegisterAgent) (*registrytypes.MsgRegisterAgentResponse, error) {
	// 保留原指针用于断言 precompile 实际传给 MsgServer 的完整字段集。
	s.registerAgentMsg = msg
	return s.registerAgentResponse, nil
}

func (s *capturingRegistryMsgServer) UpdateAgent(_ context.Context, msg *registrytypes.MsgUpdateAgent) (*registrytypes.MsgUpdateAgentResponse, error) {
	// Update 响应本身无字段，测试关注 Msg 适配和 success/event 输出。
	s.updateAgentMsg = msg
	return &registrytypes.MsgUpdateAgentResponse{}, nil
}

func (s *capturingRegistryMsgServer) RegisterWorkflow(_ context.Context, msg *registrytypes.MsgRegisterWorkflow) (*registrytypes.MsgRegisterWorkflowResponse, error) {
	// 可注入 Workflow ID 响应，验证返回值与 indexed event topic 使用同一主键。
	s.registerWorkflowMsg = msg
	return s.registerWorkflowResult, nil
}

func (s *capturingRegistryMsgServer) UpdateWorkflow(_ context.Context, msg *registrytypes.MsgUpdateWorkflow) (*registrytypes.MsgUpdateWorkflowResponse, error) {
	// 记录 Workflow 更新字段，确保 status/metadata/step_count 的 ABI 下标没有偏移。
	s.updateWorkflowMsg = msg
	return &registrytypes.MsgUpdateWorkflowResponse{}, nil
}

// capturingStateDB 通过嵌入 vm.StateDB 继承本测试不会触发的方法，只记录 Registry EVM receipt logs。
type capturingStateDB struct {
	corevm.StateDB
	logs []*ethtypes.Log
}

func (s *capturingStateDB) AddLog(log *ethtypes.Log) {
	s.logs = append(s.logs, log)
}

func newRegistryTestContract(caller common.Address) *corevm.Contract {
	return corevm.NewContract(caller, RegistryAddress, uint256.NewInt(0), 1_000_000, nil)
}

func requireUORAmount(t *testing.T, coin sdk.Coin, expected *big.Int) {
	t.Helper()
	require.Equal(t, "uor", coin.Denom)
	// 金额比较使用十进制字符串，显式证明 uint256 没有被收窄为 uint64/int64。
	require.Equal(t, expected.String(), coin.Amount.String())
}

func requireRegistryMethodOutput(t *testing.T, method abi.Method, output []byte, expected interface{}) {
	t.Helper()
	values, err := method.Outputs.Unpack(output)
	require.NoError(t, err)
	require.Len(t, values, 1)
	require.Equal(t, expected, values[0])
}

func requireRegistryEventLog(
	t *testing.T,
	stateDB *capturingStateDB,
	precompile *Precompile,
	eventName string,
	caller common.Address,
	id uint64,
	status string,
) {
	t.Helper()
	require.Len(t, stateDB.logs, 1)
	log := stateDB.logs[0]
	event := precompile.abi.Events[eventName]
	require.Equal(t, RegistryAddress, log.Address)
	require.Equal(t, []common.Hash{event.ID, addressTopic(caller), uint64Topic(id)}, log.Topics)
	if status == "" {
		// Register 事件的字段全部 indexed，data 必须为空；这是前端 receipt 解码的稳定契约。
		require.Empty(t, log.Data)
		return
	}
	values, err := event.Inputs.NonIndexed().Unpack(log.Data)
	require.NoError(t, err)
	require.Equal(t, []interface{}{status}, values)
}
