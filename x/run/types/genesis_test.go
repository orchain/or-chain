package types_test

import (
	"math"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/types"
)

func genesisUOR(value int64) sdk.Coin { return sdk.NewInt64Coin(amount.BaseDenom, value) }

func genesisAddress(seed byte) string {
	addressBytes := make([]byte, 20)
	for i := range addressBytes {
		addressBytes[i] = seed
	}
	address, err := sdk.Bech32ifyAddressBytes("origins", addressBytes)
	if err != nil {
		panic(err)
	}
	return address
}

// validRunGenesisParams 模拟初始化命令已经显式写入 Operator 的可启动链参数。
func validRunGenesisParams() types.Params {
	params := types.DefaultParams()
	params.DefaultRunOperator = genesisAddress(9)
	return params
}

func validPendingRun() types.Run {
	return types.Run{
		RunId:              1,
		AuthorizationId:    1,
		Creator:            genesisAddress(1),
		Payee:              genesisAddress(2),
		RunType:            types.RunTypeAgent,
		TargetId:           1,
		InputHash:          "input-hash",
		InputUri:           "ipfs://input",
		PriceUor:           genesisUOR(10),
		ChargedUor:         genesisUOR(0),
		Status:             types.RunStatusPending,
		BillingMode:        registrytypes.AgentBillingModeFixed,
		BaseUor:            genesisUOR(0),
		InputTokenRateUor:  genesisUOR(0),
		OutputTokenRateUor: genesisUOR(0),
		CreatedAt:          100,
		UpdatedAt:          100,
		CreatedHeight:      42,
		ExpiresAt:          18_100,
	}
}

func genesisStateWithRun(run types.Run) *types.GenesisState {
	// Run 必须引用真实存在且 owner 一致的全局授权。测试样例同时构造
	// 授权、当前授权指针和消费流水，避免只验证 Run 局部字段却遗漏跨集合账务不变量。
	authorization := types.RunSpendAuthorization{
		AuthorizationId: run.AuthorizationId,
		Owner:           run.Creator,
		SpendLimitUor:   genesisUOR(1_000),
		SpentUor:        run.ChargedUor,
		CreatedAt:       90,
		UpdatedAt:       run.UpdatedAt,
		ExpiresAt:       10_000,
	}
	state := &types.GenesisState{
		Params:         validRunGenesisParams(),
		Runs:           []types.Run{run},
		NextRunId:      run.RunId + 1,
		Authorizations: []types.RunSpendAuthorization{authorization},
		CurrentAuthorizations: []types.CurrentRunAuthorization{{
			Owner:           run.Creator,
			AuthorizationId: run.AuthorizationId,
		}},
		NextAuthorizationId: run.AuthorizationId + 1,
	}

	// Fixed Run 只在成功完成时产生 sequence=0 的一次性扣费；
	// Token Run 则把每次累计用量落为正序流水，本测试只需构造最后一条 sequence=1。
	if run.BillingMode == registrytypes.AgentBillingModeFixed && run.Status == types.RunStatusCompleted {
		state.RunUsageCharges = []types.RunUsageCharge{{
			RunId:                 run.RunId,
			AuthorizationId:       run.AuthorizationId,
			UsageSequence:         0,
			ChargedUor:            run.ChargedUor,
			RunChargedUor:         run.ChargedUor,
			AuthorizationSpentUor: run.ChargedUor,
			ResultHash:            run.ResultHash,
			ChargedAt:             run.UpdatedAt,
		}}
	}
	if run.BillingMode == registrytypes.AgentBillingModeToken && run.LastUsageSequence > 0 {
		resultHash := run.ResultHash
		if resultHash == "" {
			resultHash = "usage-result-hash"
		}
		state.RunUsageCharges = []types.RunUsageCharge{{
			RunId:                  run.RunId,
			AuthorizationId:        run.AuthorizationId,
			UsageSequence:          run.LastUsageSequence,
			CumulativeInputTokens:  run.InputTokens,
			CumulativeOutputTokens: run.OutputTokens,
			ChargedUor:             run.ChargedUor,
			RunChargedUor:          run.ChargedUor,
			AuthorizationSpentUor:  run.ChargedUor,
			ResultHash:             resultHash,
			ChargedAt:              run.UpdatedAt,
		}}
	}
	return state
}

func TestGenesisStateValidateAcceptsDirectChargeStates(t *testing.T) {
	defaultGenesis := types.DefaultGenesis()
	require.ErrorContains(t, defaultGenesis.Validate(), "default_run_operator must not be empty")
	defaultGenesis.Params = validRunGenesisParams()
	require.NoError(t, defaultGenesis.Validate())

	pending := validPendingRun()
	require.NoError(t, genesisStateWithRun(pending).Validate())

	completed := validPendingRun()
	completed.Status = types.RunStatusCompleted
	completed.Operator = validRunGenesisParams().DefaultRunOperator
	completed.ResultUri = "ipfs://result"
	completed.ResultHash = "result-hash"
	completed.ChargedUor = genesisUOR(10)
	require.NoError(t, genesisStateWithRun(completed).Validate())

	failed := validPendingRun()
	failed.Status = types.RunStatusFailed
	failed.Operator = validRunGenesisParams().DefaultRunOperator
	// Fixed Run 失败不扣费，不再存在退款金额或托管账务恒等式。
	require.NoError(t, genesisStateWithRun(failed).Validate())
}

func TestGenesisStateValidateAcceptsCompletedTokenResult(t *testing.T) {
	run := validPendingRun()
	run.BillingMode = registrytypes.AgentBillingModeToken
	run.PriceUor = genesisUOR(0)
	run.BaseUor = genesisUOR(1)
	run.InputTokenRateUor = genesisUOR(1)
	run.OutputTokenRateUor = genesisUOR(2)
	run.TokenRateUnit = 1000
	run.Status = types.RunStatusCompleted
	run.Operator = validRunGenesisParams().DefaultRunOperator
	run.ResultUri = "ipfs://result"
	run.ResultHash = "result-hash"
	run.InputTokens = 1001
	run.OutputTokens = 1
	run.LastUsageSequence = 1
	run.ChargedUor = genesisUOR(3)

	// Token Run 保存累计用量与累计实扣；不再保存一个预先冻结的预算上限。
	require.NoError(t, genesisStateWithRun(run).Validate())
}

// TestGenesisStateValidateAcceptsZeroBaseTokenRun 锁定运行时和重启快照的一致语义：
// 纯按量 Token Run 的基础费可以为零，累计实扣只等于 Token 费用。
func TestGenesisStateValidateAcceptsZeroBaseTokenRun(t *testing.T) {
	run := validPendingRun()
	run.BillingMode = registrytypes.AgentBillingModeToken
	run.PriceUor = genesisUOR(0)
	run.BaseUor = genesisUOR(0)
	run.InputTokenRateUor = genesisUOR(1)
	run.OutputTokenRateUor = genesisUOR(2)
	run.TokenRateUnit = 1_000
	run.Status = types.RunStatusCompleted
	run.Operator = validRunGenesisParams().DefaultRunOperator
	run.ResultUri = "ipfs://result"
	run.ResultHash = "result-hash"
	run.InputTokens = 1_001
	run.OutputTokens = 1
	run.LastUsageSequence = 1
	// ceil((1001*1 + 1*2) / 1000) = 2；零基础费不能再增加 1uor。
	run.ChargedUor = genesisUOR(2)

	require.NoError(t, genesisStateWithRun(run).Validate())
}

func TestGenesisStateValidateRejectsRemovedResultSubmittedStatus(t *testing.T) {
	run := validPendingRun()
	// 拼接已删除状态，验证旧 Genesis 会被拒绝，同时不把该文本暴露为现行枚举。
	run.Status = "result_" + "submitted"
	run.Operator = validRunGenesisParams().DefaultRunOperator
	run.ResultUri = "ipfs://result"
	run.ResultHash = "result-hash"

	// 新链不再接受旧中间态，防止重建后出现结果状态与直接扣费事实不一致的存量 Run。
	require.Error(t, genesisStateWithRun(run).Validate())
}

func TestGenesisStateValidateAllowsTokenUsageBeforeFinalResult(t *testing.T) {
	run := validPendingRun()
	run.BillingMode = registrytypes.AgentBillingModeToken
	run.PriceUor = genesisUOR(0)
	run.BaseUor = genesisUOR(1)
	run.InputTokenRateUor = genesisUOR(3)
	run.OutputTokenRateUor = genesisUOR(7)
	run.TokenRateUnit = 1000
	run.InputTokens = 10
	run.OutputTokens = 20
	run.LastUsageSequence = 1
	run.ChargedUor = genesisUOR(2)

	// 多轮 Chat 会在 Run 仍为 running 时逐轮扣费，因此累计用量不能再只允许出现在 completed。
	run.Status = types.RunStatusRunning
	run.Operator = validRunGenesisParams().DefaultRunOperator
	require.NoError(t, genesisStateWithRun(run).Validate())

	failed := run
	failed.Status = types.RunStatusFailed
	// 已经成功扣除的历史轮次不会因后续失败而退款，所以 failed Token Run 可以保留 charged_uor。
	require.NoError(t, genesisStateWithRun(failed).Validate())
}

func TestGenesisStateValidateAcceptsExhaustedRunIDSequence(t *testing.T) {
	run := validPendingRun()
	run.RunId = math.MaxUint64 - 1
	state := genesisStateWithRun(run)
	state.NextRunId = math.MaxUint64
	// MaxUint64 作为“无可分配 ID”的序列哨兵必须可导入导出；真正创建时仍返回 overflow。
	require.NoError(t, state.Validate())
}

func TestGenesisStateValidateRejectsBrokenDirectChargeAccounting(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*types.Run, *types.GenesisState)
	}{
		{name: "missing payee", mutate: func(run *types.Run, _ *types.GenesisState) { run.Payee = "" }},
		{name: "missing authorization", mutate: func(run *types.Run, _ *types.GenesisState) { run.AuthorizationId = 0 }},
		{name: "non evm creator length", mutate: func(run *types.Run, _ *types.GenesisState) {
			addressBytes := make([]byte, 32)
			for i := range addressBytes {
				addressBytes[i] = 9
			}
			run.Creator, _ = sdk.Bech32ifyAddressBytes("origins", addressBytes)
		}},
		{name: "zero creator", mutate: func(run *types.Run, _ *types.GenesisState) {
			// 零地址具备合法 Bech32 校验和与 20 字节长度，但没有可用签名私钥。
			run.Creator, _ = sdk.Bech32ifyAddressBytes("origins", make([]byte, 20))
		}},
		{name: "wrong price denom", mutate: func(run *types.Run, _ *types.GenesisState) {
			run.PriceUor = sdk.NewInt64Coin("uatom", 10)
		}},
		{name: "pending fixed already charged", mutate: func(run *types.Run, _ *types.GenesisState) {
			run.ChargedUor = genesisUOR(1)
		}},
		{name: "completed fixed wrong charge", mutate: func(run *types.Run, _ *types.GenesisState) {
			run.Status = types.RunStatusCompleted
			run.Operator = validRunGenesisParams().DefaultRunOperator
			run.ResultUri = "ipfs://result"
			run.ResultHash = "result-hash"
			run.ChargedUor = genesisUOR(9)
		}},
		{name: "failed fixed charged", mutate: func(run *types.Run, _ *types.GenesisState) {
			run.Status = types.RunStatusFailed
			run.Operator = validRunGenesisParams().DefaultRunOperator
			run.ChargedUor = genesisUOR(1)
		}},
		{name: "token exposes fixed price", mutate: func(run *types.Run, _ *types.GenesisState) {
			run.BillingMode = registrytypes.AgentBillingModeToken
			run.BaseUor = genesisUOR(1)
			run.InputTokenRateUor = genesisUOR(3)
			run.OutputTokenRateUor = genesisUOR(7)
			run.TokenRateUnit = 1000
			// 保留原 fixed price 会让 Token Run 出现第二个可疑金额来源，必须拒绝。
		}},
		{name: "next id overlaps", mutate: func(_ *types.Run, state *types.GenesisState) { state.NextRunId = 1 }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state := genesisStateWithRun(validPendingRun())
			test.mutate(&state.Runs[0], state)
			require.Error(t, state.Validate())
		})
	}
}
