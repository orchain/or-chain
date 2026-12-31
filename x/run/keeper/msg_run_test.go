package keeper_test

import (
	"errors"
	"testing"
	"time"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	runtypes "orchain/x/run/types"
)

func TestCreateAgentRunBindsCurrentAuthorizationWithoutMovingOR(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	authorizationID := createRunAuthorization(t, f, server, creator, 50)

	response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
	})
	require.NoError(t, err)
	run, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)

	require.Equal(t, authorizationID, run.AuthorizationId)
	require.Equal(t, testAddress(t, 2), run.Payee)
	require.True(t, run.PriceUor.Equal(testUOR(10)))
	require.True(t, run.ChargedUor.IsZero())
	require.Equal(t, testUOR(100), testBalance(t, f, creator))
	require.Zero(t, f.bank.sendCalls)

	// Run 保存创建时价格与收款人快照；Registry 后续改价或改 owner
	// 只能影响新 Run，不能改变已经被授权并开始执行的账单。
	changed := f.registry.agents[1]
	changed.PriceUor = testUOR(99)
	changed.Owner = testAddress(t, 9)
	f.registry.agents[1] = changed
	stored, err := f.keeper.GetRun(f.ctx, response.RunId)
	require.NoError(t, err)
	require.True(t, stored.PriceUor.Equal(testUOR(10)))
	require.Equal(t, testAddress(t, 2), stored.Payee)
}

func TestCreateAgentRunForUsesCurrentOperatorAndUserAuthorization(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	operator := testRunOperator(t)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	authorization, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: creator, SpendLimitUor: testUOR(50), ExpiresAt: 200, AllowPlatformRunCreation: true,
	})
	require.NoError(t, err)

	created, err := server.CreateAgentRunFor(f.ctx, &runtypes.MsgCreateAgentRunFor{
		Operator: operator, Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://delegated-input",
	})
	require.NoError(t, err)
	run, err := f.keeper.GetRun(f.ctx, created.RunId)
	require.NoError(t, err)
	require.Equal(t, creator, run.Creator, "Operator 只代付 Gas，Run 与消费授权必须归属用户")
	require.Equal(t, authorization.AuthorizationId, run.AuthorizationId)
	require.True(t, run.ChargedUor.IsZero(), "创建 Run 本身不得扣除用户业务费用")
	require.Zero(t, f.bank.sendCalls)
}

func TestCreateAgentRunForRejectsDisabledPermissionAndOldOperator(t *testing.T) {
	for _, test := range []struct {
		name     string
		allowed  bool
		operator func(*testing.T) string
	}{
		{name: "用户禁止平台代建", allowed: false, operator: testRunOperator},
		{name: "非当前 Operator", allowed: true, operator: func(t *testing.T) string { return testAddress(t, 0x6b) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := initFixture(t)
			server := keeper.NewMsgServerImpl(f.keeper)
			creator := testAddress(t, 1)
			f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
			setTestBalance(t, f, creator, 100)
			_, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
				Owner: creator, SpendLimitUor: testUOR(50), ExpiresAt: 200, AllowPlatformRunCreation: test.allowed,
			})
			require.NoError(t, err)

			_, err = server.CreateAgentRunFor(f.ctx, &runtypes.MsgCreateAgentRunFor{
				Operator: test.operator(t), Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://delegated-input",
			})
			require.ErrorIs(t, err, runtypes.ErrUnauthorized)
			require.Zero(t, f.bank.sendCalls)
		})
	}
}

func TestCreateTokenAndWorkflowRunsUseMinimumChargePrecheckWithoutTransfer(t *testing.T) {
	tests := []struct {
		name          string
		register      func(*fixture)
		create        func(runtypes.MsgServer, *fixture, string) (uint64, error)
		wantMode      string
		wantMinimum   sdk.Coin
		wantFixedCost sdk.Coin
	}{
		{
			name: "零基础费 Token Agent 使用 1uor 做创建预检",
			register: func(f *fixture) {
				agent := validTokenAgent(t, 1, 2)
				agent.BaseUor = testUOR(0)
				f.registry.agents[1] = agent
			},
			create: func(server runtypes.MsgServer, f *fixture, creator string) (uint64, error) {
				response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
					Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://token",
				})
				if err != nil {
					return 0, err
				}
				return response.RunId, nil
			},
			wantMode:      registrytypes.AgentBillingModeToken,
			wantMinimum:   testUOR(1),
			wantFixedCost: testUOR(0),
		},
		{
			name: "Workflow 按固定价格做创建预检",
			register: func(f *fixture) {
				f.registry.workflows[1] = validWorkflow(t, 1, 2, 7, 2, registrytypes.RegistryStatusActive)
			},
			create: func(server runtypes.MsgServer, f *fixture, creator string) (uint64, error) {
				response, err := server.CreateWorkflowRun(f.ctx, &runtypes.MsgCreateWorkflowRun{
					Creator: creator, WorkflowId: 1, InputHash: testInputHash, InputUri: "ipfs://workflow",
				})
				if err != nil {
					return 0, err
				}
				return response.RunId, nil
			},
			wantMode:      registrytypes.AgentBillingModeFixed,
			wantMinimum:   testUOR(7),
			wantFixedCost: testUOR(7),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := initFixture(t)
			server := keeper.NewMsgServerImpl(f.keeper)
			creator := testAddress(t, 1)
			test.register(f)
			setTestBalance(t, f, creator, test.wantMinimum.Amount.Int64())
			createRunAuthorization(t, f, server, creator, test.wantMinimum.Amount.Int64())

			runID, err := test.create(server, f, creator)
			require.NoError(t, err)
			run, err := f.keeper.GetRun(f.ctx, runID)
			require.NoError(t, err)
			require.Equal(t, test.wantMode, run.BillingMode)
			require.True(t, run.PriceUor.Equal(test.wantFixedCost))
			require.True(t, run.ChargedUor.IsZero())
			if test.wantMode == registrytypes.AgentBillingModeToken {
				// 1uor 只用于创建预检，真实计费快照必须继续保存 Agent 配置的零基础费。
				require.True(t, run.BaseUor.Equal(testUOR(0)))
			}
			require.Equal(t, test.wantMinimum, testBalance(t, f, creator))
			require.Zero(t, f.bank.sendCalls)
		})
	}
}

// TestCreateZeroBaseTokenRunStillRequiresOneUOR 锁定创建预检和真实账单的边界：
// 零基础费不允许零余额启动 Run，但 1uor 预检不能产生任何转账或隐藏费用。
func TestCreateZeroBaseTokenRunStillRequiresOneUOR(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	agent := validTokenAgent(t, 1, 2)
	agent.BaseUor = testUOR(0)
	f.registry.agents[1] = agent
	createRunAuthorization(t, f, server, creator, 1)
	setTestBalance(t, f, creator, 0)

	_, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://zero-base",
	})
	require.Error(t, err)
	require.True(t, runtypes.ErrInsufficientBalance.Is(err))
	require.Zero(t, f.bank.sendCalls)
}

func TestCreateRunRejectsUnavailableAuthorizationOrMinimumFunds(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*fixture, runtypes.MsgServer, string)
	}{
		{name: "没有授权", setup: func(f *fixture, _ runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 100)
		}},
		{name: "授权剩余额度不足", setup: func(f *fixture, server runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 100)
			createRunAuthorization(t, f, server, creator, 9)
		}},
		{name: "钱包可用余额不足", setup: func(f *fixture, server runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 9)
			createRunAuthorization(t, f, server, creator, 100)
		}},
		{name: "授权已撤销", setup: func(f *fixture, server runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 100)
			id := createRunAuthorization(t, f, server, creator, 100)
			_, err := server.RevokeRunAuthorization(f.ctx, &runtypes.MsgRevokeRunAuthorization{Owner: creator, AuthorizationId: id})
			require.NoError(t, err)
		}},
		{name: "授权已过期", setup: func(f *fixture, server runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 100)
			createRunAuthorization(t, f, server, creator, 100)
			f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(1_001, 0))
		}},
		{name: "授权已耗尽", setup: func(f *fixture, server runtypes.MsgServer, creator string) {
			setTestBalance(t, f, creator, 100)
			id := createRunAuthorization(t, f, server, creator, 100)
			authorization, err := f.keeper.GetAuthorization(f.ctx, id)
			require.NoError(t, err)
			authorization.SpentUor = authorization.SpendLimitUor
			require.NoError(t, f.keeper.Authorizations.Set(f.ctx, id, authorization))
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := initFixture(t)
			server := keeper.NewMsgServerImpl(f.keeper)
			creator := testAddress(t, 1)
			f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
			test.setup(f, server, creator)

			_, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
				Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
			})
			require.Error(t, err)
			require.Zero(t, f.bank.sendCalls)
		})
	}
}

func TestRecordRunUsageChargesCumulativeDeltaAndRejectsReplay(t *testing.T) {
	f, server, creator, runID := setupRunningTokenRun(t, 100, 100)
	payee := testAddress(t, 2)

	_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1, CumulativeOutputTokens: 1, ResultHash: testResultHash,
	})
	require.NoError(t, err)
	_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 2, CumulativeInputTokens: 1_001, CumulativeOutputTokens: 1, ResultHash: testResultHash,
	})
	require.NoError(t, err)

	run, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	require.True(t, run.ChargedUor.Equal(testUOR(3)))
	require.Equal(t, uint64(2), run.LastUsageSequence)
	require.Equal(t, testUOR(97), testBalance(t, f, creator))
	require.Equal(t, testUOR(3), testBalance(t, f, payee))
	// 每笔用量只允许发生一次 creator→payee 直达转账；
	// 两条消费流水应对应两次 Bank 调用，不能重新引入账户→模块→账户的双调用。
	require.Equal(t, 2, f.bank.sendCalls)

	firstCharge, err := f.keeper.RunUsageCharges.Get(f.ctx, collections.Join(runID, uint64(1)))
	require.NoError(t, err)
	secondCharge, err := f.keeper.RunUsageCharges.Get(f.ctx, collections.Join(runID, uint64(2)))
	require.NoError(t, err)
	require.True(t, firstCharge.ChargedUor.Equal(testUOR(2)))
	require.True(t, secondCharge.ChargedUor.Equal(testUOR(1)))

	_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 2, CumulativeInputTokens: 1_001, CumulativeOutputTokens: 1, ResultHash: testResultHash,
	})
	require.Error(t, err)
	require.True(t, runtypes.ErrUsageAlreadyRecorded.Is(err))
	require.Equal(t, 2, f.bank.sendCalls)
}

// TestZeroBaseTokenRunChargesOnlyCumulativeUsageDelta 验证多轮 Chat 共用一个 Run 时，
// 零基础费不会被替换成隐藏费用，每轮只移动相对上一轮累计账单的增量。
func TestZeroBaseTokenRunChargesOnlyCumulativeUsageDelta(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	agent := validTokenAgent(t, 1, 2)
	agent.BaseUor = testUOR(0)
	agent.InputTokenRateUor = testUOR(100)
	agent.OutputTokenRateUor = testUOR(200)
	agent.TokenRateUnit = 1_000
	f.registry.agents[1] = agent
	setTestBalance(t, f, creator, 1_000)
	createRunAuthorization(t, f, server, creator, 1_000)
	runID := createAndStartAgentRun(t, f, server, creator)

	_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1_000, ResultHash: testResultHash,
	})
	require.NoError(t, err)
	first, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	require.True(t, first.ChargedUor.Equal(testUOR(100)))

	_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 2, CumulativeInputTokens: 1_000, CumulativeOutputTokens: 500,
		ResultHash: testInputHash,
	})
	require.NoError(t, err)
	second, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	// 新累计费用为 200uor，第二轮只应新增扣除 100uor；若重复增加基础费或预检 1uor，此断言会失败。
	require.True(t, second.ChargedUor.Equal(testUOR(200)))
	require.Equal(t, testUOR(800), testBalance(t, f, creator))
	require.Equal(t, 2, f.bank.sendCalls)
}

func TestRecordRunUsageRejectsInvalidSequenceAndCumulativeRegression(t *testing.T) {
	f, server, _, runID := setupRunningTokenRun(t, 100, 100)
	_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1_000, CumulativeOutputTokens: 1, ResultHash: testResultHash,
	})
	require.NoError(t, err)

	tests := []struct {
		name     string
		sequence uint64
		input    uint64
		output   uint64
	}{
		{name: "跳号", sequence: 3, input: 2_000, output: 1},
		{name: "输入累计倒退", sequence: 2, input: 999, output: 1},
		{name: "输出累计倒退", sequence: 2, input: 1_000, output: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
				Operator: testRunOperator(t),
				RunId:    runID, UsageSequence: test.sequence,
				CumulativeInputTokens: test.input, CumulativeOutputTokens: test.output,
				ResultHash: testResultHash,
			})
			require.Error(t, err)
		})
	}
}

func TestRunChargeRequiresSameCurrentActiveAuthorizationAndEnoughFunds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*fixture, runtypes.MsgServer, string, uint64)
	}{
		{name: "current 授权已更换", mutate: func(f *fixture, server runtypes.MsgServer, creator string, authorizationID uint64) {
			_, err := server.RevokeRunAuthorization(f.ctx, &runtypes.MsgRevokeRunAuthorization{Owner: creator, AuthorizationId: authorizationID})
			require.NoError(t, err)
			createRunAuthorization(t, f, server, creator, 100)
		}},
		{name: "授权已撤销", mutate: func(f *fixture, server runtypes.MsgServer, creator string, authorizationID uint64) {
			_, err := server.RevokeRunAuthorization(f.ctx, &runtypes.MsgRevokeRunAuthorization{Owner: creator, AuthorizationId: authorizationID})
			require.NoError(t, err)
		}},
		{name: "授权已过期", mutate: func(f *fixture, _ runtypes.MsgServer, _ string, _ uint64) {
			f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockTime(time.Unix(1_001, 0))
		}},
		{name: "钱包余额不足", mutate: func(f *fixture, _ runtypes.MsgServer, creator string, _ uint64) {
			setTestBalance(t, f, creator, 1)
		}},
		{name: "授权剩余不足", mutate: func(f *fixture, _ runtypes.MsgServer, _ string, authorizationID uint64) {
			authorization, err := f.keeper.GetAuthorization(f.ctx, authorizationID)
			require.NoError(t, err)
			authorization.SpendLimitUor = testUOR(1)
			require.NoError(t, f.keeper.Authorizations.Set(f.ctx, authorizationID, authorization))
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, server, creator, runID := setupRunningTokenRun(t, 100, 100)
			run, err := f.keeper.GetRun(f.ctx, runID)
			require.NoError(t, err)
			test.mutate(f, server, creator, run.AuthorizationId)

			_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
				Operator: testRunOperator(t), RunId: runID,
				UsageSequence: 1, CumulativeInputTokens: 1, ResultHash: testResultHash,
			})
			require.Error(t, err)
			stored, getErr := f.keeper.GetRun(f.ctx, runID)
			require.NoError(t, getErr)
			require.True(t, stored.ChargedUor.IsZero())
		})
	}
}

func TestSharedAuthorizationCannotOverspendAcrossRuns(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	agent := validTokenAgent(t, 1, 2)
	agent.InputTokenRateUor = testUOR(1)
	agent.OutputTokenRateUor = testUOR(1)
	agent.TokenRateUnit = 1
	f.registry.agents[1] = agent
	setTestBalance(t, f, creator, 100)
	authorizationID := createRunAuthorization(t, f, server, creator, 5)
	first := createAndStartAgentRun(t, f, server, creator)
	second := createAndStartAgentRun(t, f, server, creator)

	_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: first,
		UsageSequence: 1, CumulativeInputTokens: 2, ResultHash: testResultHash,
	})
	require.NoError(t, err)
	_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: second,
		UsageSequence: 1, CumulativeInputTokens: 3, ResultHash: testResultHash,
	})
	require.Error(t, err)
	require.True(t, runtypes.ErrInsufficientBalance.Is(err))

	authorization, err := f.keeper.GetAuthorization(f.ctx, authorizationID)
	require.NoError(t, err)
	// 第一条累计费用是 base 1 + input 2 = 3；第二条需要 4，
	// 全局剩余只有 2，所以不能因为属于另一个 AgentRun 就绕过同一授权上限。
	require.True(t, authorization.SpentUor.Equal(testUOR(3)))
	secondRun, err := f.keeper.GetRun(f.ctx, second)
	require.NoError(t, err)
	require.True(t, secondRun.ChargedUor.IsZero())
}

func TestBankFailuresDoNotWriteRunAuthorizationOrChargeState(t *testing.T) {
	f, server, creator, runID := setupRunningTokenRun(t, 100, 100)
	payee := testAddress(t, 2)
	runBefore, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	authorizationBefore, err := f.keeper.GetAuthorization(f.ctx, runBefore.AuthorizationId)
	require.NoError(t, err)
	creatorBalanceBefore := testBalance(t, f, creator)
	payeeBalanceBefore := testBalance(t, f, payee)
	// 直达模式只有一次 Bank 转账；模拟该调用失败即可覆盖付款失败时
	// creator/payee 余额、授权累计、Run 累计和消费流水都不得发生变化的业务边界。
	f.bank.accountSendErr = errors.New("direct payment failed")

	_, err = server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1, ResultHash: testResultHash,
	})
	require.Error(t, err)
	runAfter, getErr := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, getErr)
	authorizationAfter, getErr := f.keeper.GetAuthorization(f.ctx, runBefore.AuthorizationId)
	require.NoError(t, getErr)
	require.EqualExportedValues(t, runBefore, runAfter)
	require.EqualExportedValues(t, authorizationBefore, authorizationAfter)
	require.Equal(t, creatorBalanceBefore, testBalance(t, f, creator))
	require.Equal(t, payeeBalanceBefore, testBalance(t, f, payee))
	hasCharge, getErr := f.keeper.RunUsageCharges.Has(f.ctx, collections.Join(runID, uint64(1)))
	require.NoError(t, getErr)
	require.False(t, hasCharge)
}

func TestCompleteFixedRunChargesSnapshotPriceOnce(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	payee := testAddress(t, 2)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	createRunAuthorization(t, f, server, creator, 100)
	runID := createAndStartAgentRun(t, f, server, creator)

	_, err := server.CompleteRunResult(f.ctx, &runtypes.MsgCompleteRunResult{
		Operator: testRunOperator(t), RunId: runID,
		ResultUri: "ipfs://result", ResultHash: testResultHash,
	})
	require.NoError(t, err)
	run, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusCompleted, run.Status)
	require.True(t, run.ChargedUor.Equal(testUOR(10)))
	require.Equal(t, testUOR(90), testBalance(t, f, creator))
	require.Equal(t, testUOR(10), testBalance(t, f, payee))
	require.Equal(t, 1, f.bank.sendCalls)

	_, err = server.CompleteRunResult(f.ctx, &runtypes.MsgCompleteRunResult{
		Operator: testRunOperator(t), RunId: runID,
		ResultUri: "ipfs://result", ResultHash: testResultHash,
	})
	require.Error(t, err)
	require.True(t, runtypes.ErrAlreadySettled.Is(err))
	require.Equal(t, testUOR(90), testBalance(t, f, creator))
}

func TestFixedFailureAndInvalidUsageNeverCharge(t *testing.T) {
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validFixedAgent(t, 1, 2, 10, registrytypes.RegistryStatusActive)
	setTestBalance(t, f, creator, 100)
	createRunAuthorization(t, f, server, creator, 100)
	runID := createAndStartAgentRun(t, f, server, creator)

	_, err := server.CompleteRunResult(f.ctx, &runtypes.MsgCompleteRunResult{
		Operator: testRunOperator(t), RunId: runID,
		ResultUri: "ipfs://result", ResultHash: testResultHash,
		UsageSequence: 1, CumulativeInputTokens: 1,
	})
	require.Error(t, err)
	_, err = server.UpdateRunStatus(f.ctx, &runtypes.MsgUpdateRunStatus{
		Operator: testRunOperator(t), RunId: runID,
		Status: runtypes.RunStatusFailed,
	})
	require.NoError(t, err)

	run, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusFailed, run.Status)
	require.True(t, run.ChargedUor.IsZero())
	require.Equal(t, testUOR(100), testBalance(t, f, creator))
	require.Zero(t, f.bank.sendCalls)
}

func TestCompleteTokenRunCanReuseLastRecordedUsageWithAggregateResultWithoutSecondCharge(t *testing.T) {
	f, server, creator, runID := setupRunningTokenRun(t, 100, 100)
	_, err := server.RecordRunUsage(f.ctx, &runtypes.MsgRecordRunUsage{
		Operator: testRunOperator(t), RunId: runID,
		UsageSequence: 1, CumulativeInputTokens: 1, CumulativeOutputTokens: 1, ResultHash: testResultHash,
	})
	require.NoError(t, err)
	balanceAfterUsage := testBalance(t, f, creator)
	sendCallsAfterUsage := f.bank.sendCalls

	// 多轮 Chat 的最后一条消费流水只承诺最后一轮回答，而 Run 终态需要承诺完整会话摘要。
	// 两者共享已确认累计用量但允许不同 result_hash；完成动作不得为此制造零增量流水或再次扣费。
	_, err = server.CompleteRunResult(f.ctx, &runtypes.MsgCompleteRunResult{
		Operator: testRunOperator(t), RunId: runID,
		ResultUri: "ipfs://aggregate-result", ResultHash: testInputHash,
		UsageSequence: 1, CumulativeInputTokens: 1, CumulativeOutputTokens: 1,
	})
	require.NoError(t, err)
	run, err := f.keeper.GetRun(f.ctx, runID)
	require.NoError(t, err)
	require.Equal(t, runtypes.RunStatusCompleted, run.Status)
	require.True(t, run.ChargedUor.Equal(testUOR(2)))
	require.Equal(t, testInputHash, run.ResultHash)
	require.Equal(t, balanceAfterUsage, testBalance(t, f, creator))
	require.Equal(t, sendCallsAfterUsage, f.bank.sendCalls)
	lastCharge, err := f.keeper.RunUsageCharges.Get(f.ctx, collections.Join(runID, uint64(1)))
	require.NoError(t, err)
	require.Equal(t, testResultHash, lastCharge.ResultHash)
}

func createRunAuthorization(
	t *testing.T,
	f *fixture,
	server runtypes.MsgServer,
	owner string,
	limit int64,
) uint64 {
	t.Helper()
	response, err := server.CreateRunAuthorization(f.ctx, &runtypes.MsgCreateRunAuthorization{
		Owner: owner, SpendLimitUor: testUOR(limit), ExpiresAt: 1_000,
	})
	require.NoError(t, err)
	return response.AuthorizationId
}

func createAndStartAgentRun(
	t *testing.T,
	f *fixture,
	server runtypes.MsgServer,
	creator string,
) uint64 {
	t.Helper()
	response, err := server.CreateAgentRun(f.ctx, &runtypes.MsgCreateAgentRun{
		Creator: creator, AgentId: 1, InputHash: testInputHash, InputUri: "ipfs://input",
	})
	require.NoError(t, err)
	_, err = server.UpdateRunStatus(f.ctx, &runtypes.MsgUpdateRunStatus{
		Operator: testRunOperator(t), RunId: response.RunId,
		Status: runtypes.RunStatusRunning,
	})
	require.NoError(t, err)
	return response.RunId
}

func setupRunningTokenRun(
	t *testing.T,
	authorizationLimit int64,
	walletBalance int64,
) (*fixture, runtypes.MsgServer, string, uint64) {
	t.Helper()
	f := initFixture(t)
	server := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)
	f.registry.agents[1] = validTokenAgent(t, 1, 2)
	setTestBalance(t, f, creator, walletBalance)
	createRunAuthorization(t, f, server, creator, authorizationLimit)
	runID := createAndStartAgentRun(t, f, server, creator)
	return f, server, creator, runID
}
