package origins

import (
	"context"
	"encoding/hex"
	"math"
	"math/big"
	"strconv"
	"testing"

	"cosmossdk.io/collections"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	registrytypes "orchain/x/registry/types"
	runtypes "orchain/x/run/types"
)

// runPrecompileMsgRecorder 记录 ABI 适配后的原生消息，并按测试需要模拟 MsgServer 成功后的状态变化。
type runPrecompileMsgRecorder struct {
	runtypes.UnimplementedMsgServer
	keeper            *runPrecompileKeeperStub
	createAuthMsg     *runtypes.MsgCreateRunAuthorization
	updateAuthMsg     *runtypes.MsgUpdateRunAuthorization
	setPlatformMsg    *runtypes.MsgSetPlatformRunCreation
	revokeAuthMsg     *runtypes.MsgRevokeRunAuthorization
	createAgentMsg    *runtypes.MsgCreateAgentRun
	createAgentForMsg *runtypes.MsgCreateAgentRunFor
	statusMsg         *runtypes.MsgUpdateRunStatus
	usageMsg          *runtypes.MsgRecordRunUsage
	completeMsg       *runtypes.MsgCompleteRunResult
	authorizationID   uint64
	runID             uint64
}

func (s *runPrecompileMsgRecorder) CreateRunAuthorization(
	_ context.Context,
	msg *runtypes.MsgCreateRunAuthorization,
) (*runtypes.MsgCreateRunAuthorizationResponse, error) {
	s.createAuthMsg = msg
	return &runtypes.MsgCreateRunAuthorizationResponse{AuthorizationId: s.authorizationID}, nil
}

func (s *runPrecompileMsgRecorder) UpdateRunAuthorization(
	_ context.Context,
	msg *runtypes.MsgUpdateRunAuthorization,
) (*runtypes.MsgUpdateRunAuthorizationResponse, error) {
	s.updateAuthMsg = msg
	return &runtypes.MsgUpdateRunAuthorizationResponse{}, nil
}

func (s *runPrecompileMsgRecorder) SetPlatformRunCreation(
	_ context.Context,
	msg *runtypes.MsgSetPlatformRunCreation,
) (*runtypes.MsgSetPlatformRunCreationResponse, error) {
	s.setPlatformMsg = msg
	return &runtypes.MsgSetPlatformRunCreationResponse{}, nil
}

func (s *runPrecompileMsgRecorder) RevokeRunAuthorization(
	_ context.Context,
	msg *runtypes.MsgRevokeRunAuthorization,
) (*runtypes.MsgRevokeRunAuthorizationResponse, error) {
	s.revokeAuthMsg = msg
	return &runtypes.MsgRevokeRunAuthorizationResponse{}, nil
}

func (s *runPrecompileMsgRecorder) CreateAgentRun(
	_ context.Context,
	msg *runtypes.MsgCreateAgentRun,
) (*runtypes.MsgCreateAgentRunResponse, error) {
	s.createAgentMsg = msg
	return &runtypes.MsgCreateAgentRunResponse{RunId: s.runID}, nil
}

func (s *runPrecompileMsgRecorder) CreateAgentRunFor(
	_ context.Context,
	msg *runtypes.MsgCreateAgentRunFor,
) (*runtypes.MsgCreateAgentRunForResponse, error) {
	s.createAgentForMsg = msg
	return &runtypes.MsgCreateAgentRunForResponse{RunId: s.runID}, nil
}

func (s *runPrecompileMsgRecorder) UpdateRunStatus(
	_ context.Context,
	msg *runtypes.MsgUpdateRunStatus,
) (*runtypes.MsgUpdateRunStatusResponse, error) {
	s.statusMsg = msg
	return &runtypes.MsgUpdateRunStatusResponse{}, nil
}

func (s *runPrecompileMsgRecorder) RecordRunUsage(
	_ context.Context,
	msg *runtypes.MsgRecordRunUsage,
) (*runtypes.MsgRecordRunUsageResponse, error) {
	s.usageMsg = msg
	return &runtypes.MsgRecordRunUsageResponse{}, nil
}

func (s *runPrecompileMsgRecorder) CompleteRunResult(
	ctx context.Context,
	msg *runtypes.MsgCompleteRunResult,
) (*runtypes.MsgCompleteRunResultResponse, error) {
	s.completeMsg = msg
	if s.keeper != nil {
		run := s.keeper.runs[msg.RunId]
		run.Status = runtypes.RunStatusCompleted
		run.ChargedUor = sdk.NewInt64Coin(amount.BaseDenom, 10)
		s.keeper.runs[msg.RunId] = run
		s.keeper.charges[collections.Join(msg.RunId, msg.UsageSequence)] = runtypes.RunUsageCharge{
			RunId: msg.RunId, AuthorizationId: run.AuthorizationId, UsageSequence: msg.UsageSequence,
			ChargedUor:            sdk.NewInt64Coin(amount.BaseDenom, 10),
			RunChargedUor:         sdk.NewInt64Coin(amount.BaseDenom, 10),
			AuthorizationSpentUor: sdk.NewInt64Coin(amount.BaseDenom, 10),
		}
		// 生产 keeper 只在真实产生新扣费时发出该事件。测试桩同步模拟这一行为，
		// 让预编译通过 SDK 事件增量镜像 EVM 日志，而不是依赖权限校验前的状态探测。
		sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(
			runtypes.EventTypeRunUsageCharged,
			sdk.NewAttribute(runtypes.AttributeKeyUsageSequence, strconv.FormatUint(msg.UsageSequence, 10)),
		))
	}
	return &runtypes.MsgCompleteRunResultResponse{}, nil
}

type runPrecompileKeeperStub struct {
	runs           map[uint64]runtypes.Run
	authorizations map[uint64]runtypes.RunSpendAuthorization
	charges        map[collections.Pair[uint64, uint64]]runtypes.RunUsageCharge
}

func newRunPrecompileKeeperStub() *runPrecompileKeeperStub {
	return &runPrecompileKeeperStub{
		runs:           map[uint64]runtypes.Run{},
		authorizations: map[uint64]runtypes.RunSpendAuthorization{},
		charges:        map[collections.Pair[uint64, uint64]]runtypes.RunUsageCharge{},
	}
}

func (s *runPrecompileKeeperStub) GetRun(_ context.Context, runID uint64) (runtypes.Run, error) {
	return s.runs[runID], nil
}

func (s *runPrecompileKeeperStub) GetAuthorization(
	_ context.Context,
	authorizationID uint64,
) (runtypes.RunSpendAuthorization, error) {
	return s.authorizations[authorizationID], nil
}

func (s *runPrecompileKeeperStub) GetRunUsageCharge(
	_ context.Context,
	key collections.Pair[uint64, uint64],
) (runtypes.RunUsageCharge, error) {
	for candidate, charge := range s.charges {
		if candidate.K1() == key.K1() && candidate.K2() == key.K2() {
			return charge, nil
		}
	}
	return runtypes.RunUsageCharge{}, nil
}

// runPrecompileLogStateDB 只覆盖 AddLog；被测 handler 不应触碰其他 EVM 状态方法。
type runPrecompileLogStateDB struct {
	corevm.StateDB
	logs []*ethtypes.Log
}

func (s *runPrecompileLogStateDB) AddLog(log *ethtypes.Log) {
	s.logs = append(s.logs, log)
}

func TestRunPrecompileAuthorizationMethodsMapCallerAndEmitEvents(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	caller := common.HexToAddress("0x1111111111111111111111111111111111111111")
	owner, err := codec.BytesToString(caller.Bytes())
	require.NoError(t, err)
	keeperStub := newRunPrecompileKeeperStub()
	keeperStub.authorizations[9] = runtypes.RunSpendAuthorization{
		AuthorizationId: 9, Owner: owner,
		SpendLimitUor: sdk.NewInt64Coin(amount.BaseDenom, 50),
		ExpiresAt:     1_000, RevokedAt: 200,
	}
	recorder := &runPrecompileMsgRecorder{keeper: keeperStub, authorizationID: 9}
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}

	createMethod := precompile.abi.Methods[methodCreateRunAuthorization]
	output, err := precompile.createRunAuthorization(
		sdk.Context{}, stateDB, contract, &createMethod, []interface{}{big.NewInt(50), uint64(1_000), true},
	)
	require.NoError(t, err)
	unpacked, err := createMethod.Outputs.Unpack(output)
	require.NoError(t, err)
	require.Equal(t, uint64(9), unpacked[0])
	require.Equal(t, owner, recorder.createAuthMsg.Owner)
	require.True(t, recorder.createAuthMsg.SpendLimitUor.Equal(sdk.NewInt64Coin(amount.BaseDenom, 50)))
	require.Equal(t, int64(1_000), recorder.createAuthMsg.ExpiresAt)
	require.True(t, recorder.createAuthMsg.AllowPlatformRunCreation)
	require.Equal(t, RunABI.Events[eventRunAuthorizationCreated].ID, stateDB.logs[0].Topics[0])

	updateMethod := precompile.abi.Methods[methodUpdateRunAuthorization]
	_, err = precompile.updateRunAuthorization(
		sdk.Context{}, stateDB, contract, &updateMethod, []interface{}{uint64(9), big.NewInt(50), uint64(1_000)},
	)
	require.NoError(t, err)
	require.Equal(t, owner, recorder.updateAuthMsg.Owner)
	require.Equal(t, RunABI.Events[eventRunAuthorizationUpdated].ID, stateDB.logs[1].Topics[0])

	revokeMethod := precompile.abi.Methods[methodRevokeRunAuthorization]
	_, err = precompile.revokeRunAuthorization(
		sdk.Context{}, stateDB, contract, &revokeMethod, []interface{}{uint64(9)},
	)
	require.NoError(t, err)
	require.Equal(t, owner, recorder.revokeAuthMsg.Owner)
	require.Equal(t, RunABI.Events[eventRunAuthorizationRevoked].ID, stateDB.logs[2].Topics[0])

	_, err = precompile.createRunAuthorization(
		sdk.Context{}, stateDB, contract, &createMethod, []interface{}{big.NewInt(50), uint64(math.MaxUint64), true},
	)
	require.ErrorContains(t, err, "fit int64")
}

func TestRunPrecompileCreateAgentRunEmitsBillingSnapshotWithoutBudget(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	caller := common.HexToAddress("0x1111111111111111111111111111111111111111")
	payee := common.HexToAddress("0x2222222222222222222222222222222222222222")
	creatorBech32, err := codec.BytesToString(caller.Bytes())
	require.NoError(t, err)
	payeeBech32, err := codec.BytesToString(payee.Bytes())
	require.NoError(t, err)
	keeperStub := newRunPrecompileKeeperStub()
	keeperStub.runs[9] = runtypes.Run{
		RunId: 9, AuthorizationId: 4, Creator: creatorBech32, Payee: payeeBech32, TargetId: 7, RunType: runtypes.RunTypeAgent,
		PriceUor:    sdk.NewInt64Coin(amount.BaseDenom, 17),
		BillingMode: registrytypes.AgentBillingModeFixed,
		BaseUor:     amount.ZeroUORCoin(), InputTokenRateUor: amount.ZeroUORCoin(), OutputTokenRateUor: amount.ZeroUORCoin(),
	}
	recorder := &runPrecompileMsgRecorder{keeper: keeperStub, runID: 9}
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	method := precompile.abi.Methods[methodCreateAgentRun]
	contract := corevm.NewContract(caller, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}
	inputHash := [32]byte{1, 2, 3}

	output, err := precompile.createAgentRun(
		sdk.Context{}, stateDB, contract, &method,
		[]interface{}{uint64(7), inputHash, "ipfs://input"},
	)
	require.NoError(t, err)
	unpacked, err := method.Outputs.Unpack(output)
	require.NoError(t, err)
	require.Equal(t, uint64(9), unpacked[0])
	require.Equal(t, &runtypes.MsgCreateAgentRun{
		Creator: creatorBech32, AgentId: 7,
		InputHash: "0x" + hex.EncodeToString(inputHash[:]), InputUri: "ipfs://input",
	}, recorder.createAgentMsg)

	require.Len(t, stateDB.logs, 1)
	event := RunABI.Events[eventRunCreated]
	require.Equal(t, []common.Hash{
		event.ID, addressTopic(caller), addressTopic(payee), uint64Topic(9),
	}, stateDB.logs[0].Topics)
	values, err := event.Inputs.NonIndexed().Unpack(stateDB.logs[0].Data)
	require.NoError(t, err)
	require.Equal(t, uint64(4), values[0])
	require.Equal(t, uint64(7), values[1])
	require.Equal(t, runtypes.RunTypeAgent, values[2])
	require.Equal(t, int64(17), values[3].(interface{ Int64() int64 }).Int64())
}

func TestRunPrecompileCreateAgentRunForMapsActorsAndEmitsUserOwnedRun(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	operator := common.HexToAddress("0x1111111111111111111111111111111111111111")
	creator := common.HexToAddress("0x3333333333333333333333333333333333333333")
	payee := common.HexToAddress("0x2222222222222222222222222222222222222222")
	operatorBech32, err := codec.BytesToString(operator.Bytes())
	require.NoError(t, err)
	creatorBech32, err := codec.BytesToString(creator.Bytes())
	require.NoError(t, err)
	payeeBech32, err := codec.BytesToString(payee.Bytes())
	require.NoError(t, err)

	keeperStub := newRunPrecompileKeeperStub()
	keeperStub.runs[9] = runtypes.Run{
		RunId: 9, AuthorizationId: 4, Creator: creatorBech32, Payee: payeeBech32,
		TargetId: 7, RunType: runtypes.RunTypeAgent, PriceUor: sdk.NewInt64Coin(amount.BaseDenom, 17),
		BillingMode: registrytypes.AgentBillingModeFixed, BaseUor: amount.ZeroUORCoin(),
		InputTokenRateUor: amount.ZeroUORCoin(), OutputTokenRateUor: amount.ZeroUORCoin(),
	}
	recorder := &runPrecompileMsgRecorder{keeper: keeperStub, runID: 9}
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	execute, registered := precompile.executors[methodCreateAgentRunFor]
	require.True(t, registered, "createAgentRunFor 必须注册到 Run 预编译执行分发表")
	method := precompile.abi.Methods[methodCreateAgentRunFor]
	contract := corevm.NewContract(operator, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}
	inputHash := [32]byte{1, 2, 3}

	output, err := execute(
		sdk.Context{}, stateDB, contract, &method,
		[]interface{}{creator, uint64(7), inputHash, "ipfs://delegated-input"},
	)
	require.NoError(t, err)
	unpacked, err := method.Outputs.Unpack(output)
	require.NoError(t, err)
	require.Equal(t, uint64(9), unpacked[0])
	require.Equal(t, &runtypes.MsgCreateAgentRunFor{
		Operator: operatorBech32, Creator: creatorBech32, AgentId: 7,
		InputHash: "0x" + hex.EncodeToString(inputHash[:]), InputUri: "ipfs://delegated-input",
	}, recorder.createAgentForMsg)

	require.Len(t, stateDB.logs, 1)
	event := RunABI.Events[eventRunCreated]
	require.Equal(t, []common.Hash{
		event.ID, addressTopic(creator), addressTopic(payee), uint64Topic(9),
	}, stateDB.logs[0].Topics, "代建交易的 RunCreated creator 必须是用户而不是 Operator")
}

func TestRunPrecompileSetPlatformRunCreationUsesWalletCaller(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	owner := common.HexToAddress("0x1111111111111111111111111111111111111111")
	ownerBech32, err := codec.BytesToString(owner.Bytes())
	require.NoError(t, err)
	recorder := &runPrecompileMsgRecorder{}
	precompile := NewRunPrecompile(codec, recorder, newRunPrecompileKeeperStub())
	execute, registered := precompile.executors[methodSetPlatformRunCreation]
	require.True(t, registered, "setPlatformRunCreation 必须注册到 Run 预编译执行分发表")
	method := precompile.abi.Methods[methodSetPlatformRunCreation]
	contract := corevm.NewContract(owner, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}

	_, err = execute(sdk.Context{}, stateDB, contract, &method, []interface{}{uint64(9), false})
	require.NoError(t, err)
	require.Equal(t, &runtypes.MsgSetPlatformRunCreation{
		Owner: ownerBech32, AuthorizationId: 9, Allowed: false,
	}, recorder.setPlatformMsg)
	require.Len(t, stateDB.logs, 1)
	require.Equal(t, RunABI.Events[eventPlatformRunCreationUpdated].ID, stateDB.logs[0].Topics[0])
}

func TestRunPrecompileRecordUsageEmitsChainCalculatedCharge(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	operator := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	owner := common.HexToAddress("0x3333333333333333333333333333333333333333")
	payee := common.HexToAddress("0x4444444444444444444444444444444444444444")
	ownerBech32, _ := codec.BytesToString(owner.Bytes())
	payeeBech32, _ := codec.BytesToString(payee.Bytes())
	keeperStub := newRunPrecompileKeeperStub()
	keeperStub.runs[12] = runtypes.Run{RunId: 12, AuthorizationId: 8, Creator: ownerBech32, Payee: payeeBech32}
	keeperStub.charges[collections.Join(uint64(12), uint64(3))] = runtypes.RunUsageCharge{
		RunId: 12, AuthorizationId: 8, UsageSequence: 3,
		ChargedUor:            sdk.NewInt64Coin(amount.BaseDenom, 2),
		RunChargedUor:         sdk.NewInt64Coin(amount.BaseDenom, 5),
		AuthorizationSpentUor: sdk.NewInt64Coin(amount.BaseDenom, 9),
		CumulativeInputTokens: 100, CumulativeOutputTokens: 20,
	}
	recorder := &runPrecompileMsgRecorder{keeper: keeperStub}
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	method := precompile.abi.Methods[methodRecordRunUsage]
	contract := corevm.NewContract(operator, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}
	resultHash := [32]byte{0xaa}

	_, err := precompile.recordRunUsage(
		sdk.Context{}, stateDB, contract, &method,
		[]interface{}{uint64(12), uint64(3), uint64(100), uint64(20), resultHash},
	)
	require.NoError(t, err)
	require.Equal(t, uint64(3), recorder.usageMsg.UsageSequence)
	require.Equal(t, "0x"+hex.EncodeToString(resultHash[:]), recorder.usageMsg.ResultHash)
	event := RunABI.Events[eventRunUsageCharged]
	require.Equal(t, []common.Hash{
		event.ID, addressTopic(owner), addressTopic(payee), uint64Topic(12),
	}, stateDB.logs[0].Topics)
	values, err := event.Inputs.NonIndexed().Unpack(stateDB.logs[0].Data)
	require.NoError(t, err)
	require.Equal(t, uint64(8), values[0])
	require.Equal(t, uint64(3), values[1])
	require.Equal(t, int64(2), values[2].(interface{ Int64() int64 }).Int64())
}

func TestRunPrecompileCompleteFixedResultEmitsChargeThenStatus(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	operator := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	owner := common.HexToAddress("0x4444444444444444444444444444444444444444")
	payee := common.HexToAddress("0x5555555555555555555555555555555555555555")
	ownerBech32, _ := codec.BytesToString(owner.Bytes())
	payeeBech32, _ := codec.BytesToString(payee.Bytes())
	keeperStub := newRunPrecompileKeeperStub()
	keeperStub.runs[12] = runtypes.Run{
		RunId: 12, AuthorizationId: 8, Creator: ownerBech32, Payee: payeeBech32,
		ChargedUor: amount.ZeroUORCoin(),
	}
	recorder := &runPrecompileMsgRecorder{keeper: keeperStub}
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	method := precompile.abi.Methods[methodCompleteRunResult]
	contract := corevm.NewContract(operator, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}
	resultHash := [32]byte{0xaa, 0xbb}

	_, err := precompile.completeRunResult(
		sdk.Context{}, stateDB, contract, &method,
		[]interface{}{uint64(12), "urn:sha256:result", resultHash, uint64(0), uint64(0), uint64(0)},
	)
	require.NoError(t, err)
	operatorBech32, _ := codec.BytesToString(operator.Bytes())
	require.Equal(t, &runtypes.MsgCompleteRunResult{
		Operator: operatorBech32, RunId: 12, ResultUri: "urn:sha256:result",
		ResultHash: "0x" + hex.EncodeToString(resultHash[:]),
	}, recorder.completeMsg)
	require.Len(t, stateDB.logs, 2)
	// 收费事实先于 completed 状态日志，消费者可以按 receipt 顺序先更新金额再收敛生命周期。
	require.Equal(t, RunABI.Events[eventRunUsageCharged].ID, stateDB.logs[0].Topics[0])
	require.Equal(t, RunABI.Events[eventRunStatusUpdated].ID, stateDB.logs[1].Topics[0])
}

func TestRunPrecompileFailedStatusOnlyEmitsStatus(t *testing.T) {
	codec := addresscodec.NewBech32Codec("origins")
	operator := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	recorder := &runPrecompileMsgRecorder{}
	keeperStub := newRunPrecompileKeeperStub()
	precompile := NewRunPrecompile(codec, recorder, keeperStub)
	method := precompile.abi.Methods[methodUpdateRunStatus]
	contract := corevm.NewContract(operator, RunAddress, uint256.NewInt(0), 1_000_000, nil)
	stateDB := &runPrecompileLogStateDB{}

	_, err := precompile.updateRunStatus(
		sdk.Context{}, stateDB, contract, &method,
		[]interface{}{uint64(11), runtypes.RunStatusFailed},
	)
	require.NoError(t, err)
	require.Len(t, stateDB.logs, 1)
	require.Equal(t, RunABI.Events[eventRunStatusUpdated].ID, stateDB.logs[0].Topics[0])
}

func TestRunPrecompileSelectorsAndGasMatchPublishedABI(t *testing.T) {
	tests := []struct {
		method    string
		signature string
		args      []interface{}
	}{
		{methodCreateRunAuthorization, "createRunAuthorization(uint256,uint64,bool)", []interface{}{big.NewInt(20), uint64(1_000), true}},
		{methodUpdateRunAuthorization, "updateRunAuthorization(uint64,uint256,uint64)", []interface{}{uint64(1), big.NewInt(20), uint64(1_000)}},
		{"setPlatformRunCreation", "setPlatformRunCreation(uint64,bool)", []interface{}{uint64(1), true}},
		{methodRevokeRunAuthorization, "revokeRunAuthorization(uint64)", []interface{}{uint64(1)}},
		{methodCreateAgentRun, "createAgentRun(uint64,bytes32,string)", []interface{}{uint64(1), [32]byte{1}, "i"}},
		{"createAgentRunFor", "createAgentRunFor(address,uint64,bytes32,string)", []interface{}{common.HexToAddress("0x1111111111111111111111111111111111111111"), uint64(1), [32]byte{1}, "i"}},
		{methodCreateWorkflowRun, "createWorkflowRun(uint64,bytes32,string)", []interface{}{uint64(1), [32]byte{1}, "i"}},
		{methodUpdateRunStatus, "updateRunStatus(uint64,string)", []interface{}{uint64(1), "running"}},
		{methodRecordRunUsage, "recordRunUsage(uint64,uint64,uint64,uint64,bytes32)", []interface{}{uint64(1), uint64(1), uint64(2), uint64(3), [32]byte{2}}},
		{methodCompleteRunResult, "completeRunResult(uint64,string,bytes32,uint64,uint64,uint64)", []interface{}{uint64(1), "r", [32]byte{2}, uint64(1), uint64(2), uint64(3)}},
	}
	// 对接方依赖固定 selector 和 topic；使用手工核对的常量避免测试复用生产 ABI 后形成镜像断言。
	require.Len(t, RunABI.Methods[methodUpdateRunStatus].Inputs, 2)
	require.Len(t, RunABI.Events[eventRunStatusUpdated].Inputs, 3)
	require.Equal(
		t,
		common.HexToHash("0x57d4bb86adb9b6b4039c9ca13121f3a18e6f84959e458e177bbf85587c9479a6"),
		RunABI.Events[eventRunStatusUpdated].ID,
	)
	precompile := NewRunPrecompile(addresscodec.NewBech32Codec("origins"), nil, nil)
	seen := map[string]struct{}{}
	for _, test := range tests {
		calldata, err := RunABI.Pack(test.method, test.args...)
		require.NoError(t, err)
		expectedSelector := crypto.Keccak256([]byte(test.signature))[:4]
		require.Equal(t, expectedSelector, calldata[:4])
		selectorHex := hex.EncodeToString(calldata[:4])
		_, duplicated := seen[selectorHex]
		require.False(t, duplicated, "Run ABI selector collision: %s", selectorHex)
		seen[selectorHex] = struct{}{}
		require.Greater(t, precompile.RequiredGas(calldata), uint64(0))
	}
	// 平台已按这个 selector 接入代建；显式锁定字面值，避免只验证“ABI 自洽”却在签名拼写变化后静默改号。
	require.Equal(t, []byte{0xa7, 0x23, 0x12, 0x33}, RunABI.Methods[methodCreateAgentRunFor].ID)

	// 通过拼接保留“旧事件必须不存在”的断言，同时让仓库反向扫描能确认
	// 生产 ABI 和调用代码中没有残留任何旧托管事件字面量。
	_, hasRefund := RunABI.Events["Run"+"Refunded"]
	_, hasSettled := RunABI.Events["Run"+"Settled"]
	require.False(t, hasRefund)
	require.False(t, hasSettled)
	// 动态 URI 增长必须提高 gas；创建 AgentRun 已没有预算参数。
	shortCall, err := RunABI.Pack(methodCreateAgentRun, uint64(1), [32]byte{1}, "i")
	require.NoError(t, err)
	longCall, err := RunABI.Pack(methodCreateAgentRun, uint64(1), [32]byte{1}, "ipfs://a-much-longer-input-reference")
	require.NoError(t, err)
	require.Greater(t, precompile.RequiredGas(longCall), precompile.RequiredGas(shortCall))
	require.Zero(t, precompile.RequiredGas([]byte{1, 2, 3}))
	require.Zero(t, precompile.RequiredGas([]byte{0xde, 0xad, 0xbe, 0xef}))
}
