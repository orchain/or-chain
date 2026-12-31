package app

import (
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	ortokenomicstypes "orchain/x/ortokenomics/types"
)

// gasFeeTestContext 使用真实 Bank、Staking、Distribution Keeper 的独立缓存，
// 验证实际资金和佣金账本，而不是只检查假对象是否收到一次调用。
func gasFeeTestContext(t *testing.T) (*App, sdk.Context) {
	t.Helper()
	chain := newAppForORGenesisTest()
	ctx := sdk.NewContext(chain.CommitMultiStore().CacheMultiStore(), cmtproto.Header{
		Height: 2, ChainID: SimAppChainID, Time: time.Unix(1_800_000_000, 0),
	}, false, log.NewNopLogger())
	require.NoError(t, chain.BankKeeper.SetParams(ctx, banktypes.DefaultParams()))
	require.NoError(t, chain.StakingKeeper.SetParams(ctx, stakingtypes.DefaultParams()))
	require.NoError(t, chain.DistrKeeper.Params.Set(ctx, distrtypes.DefaultParams()))
	require.NoError(t, chain.DistrKeeper.FeePool.Set(ctx, distrtypes.InitialFeePool()))
	require.NoError(t, chain.OrtokenomicsKeeper.Params.Set(ctx, ortokenomicstypes.DefaultParams()))
	require.NoError(t, chain.OrtokenomicsKeeper.RewardState.Set(ctx, ortokenomicstypes.DefaultGenesis().RewardState))
	return chain, ctx
}

// gasFeeTestValidator 创建具有确定性共识地址的真实验证人及标准奖励记录。
// Tokens 是自质押与外部委托的合计；ABCI Power 单独传入，以检查分配确实使用出块奖励的权重快照。
func gasFeeTestValidator(t *testing.T, chain *App, ctx sdk.Context, seed byte, tokens string, power int64) (stakingtypes.Validator, abci.VoteInfo) {
	t.Helper()
	operatorBytes := bytesRepeatForAppTest(seed)
	operator, err := chain.StakingKeeper.ValidatorAddressCodec().BytesToString(operatorBytes)
	require.NoError(t, err)
	privateKey := ed25519.GenPrivKeyFromSecret([]byte{seed})
	validator, err := stakingtypes.NewValidator(operator, privateKey.PubKey(), stakingtypes.Description{})
	require.NoError(t, err)
	amount, ok := math.NewIntFromString(tokens)
	require.True(t, ok)
	validator.Status = stakingtypes.Bonded
	validator.Tokens = amount
	validator.DelegatorShares = math.LegacyNewDecFromInt(amount)
	validator.Commission = stakingtypes.NewCommission(math.LegacyMustNewDecFromStr("0.20"), math.LegacyMustNewDecFromStr("0.30"), math.LegacyMustNewDecFromStr("0.02"))
	require.NoError(t, chain.StakingKeeper.SetValidator(ctx, validator))
	require.NoError(t, chain.StakingKeeper.SetValidatorByConsAddr(ctx, validator))
	require.NoError(t, chain.DistrKeeper.Hooks().AfterValidatorCreated(ctx, sdk.ValAddress(operatorBytes)))
	return validator, abci.VoteInfo{
		Validator:   abci.Validator{Address: privateKey.PubKey().Address(), Power: power},
		BlockIdFlag: cmtproto.BlockIDFlagCommit,
	}
}

// fundGasFeeCollector 模拟交易执行和退款结束后的净手续费，不改变任何用户私钥或外部网络。
func fundGasFeeCollector(t *testing.T, chain *App, ctx sdk.Context, amount math.Int) {
	t.Helper()
	coins := sdk.NewCoins(sdk.NewCoin("uor", amount))
	require.NoError(t, chain.BankKeeper.MintCoins(ctx, ortokenomicstypes.ModuleName, coins))
	require.NoError(t, chain.BankKeeper.SendCoinsFromModuleToModule(ctx, ortokenomicstypes.ModuleName, authtypes.FeeCollectorName, coins))
}

// gasValidatorOutstanding 返回节点的真实未领取奖励，佣金和委托奖励都包含在此负债中。
func gasValidatorOutstanding(t *testing.T, chain *App, ctx sdk.Context, validator stakingtypes.Validator) math.LegacyDec {
	t.Helper()
	address, err := chain.StakingKeeper.ValidatorAddressCodec().StringToBytes(validator.OperatorAddress)
	require.NoError(t, err)
	outstanding, err := chain.DistrKeeper.GetValidatorOutstandingRewards(ctx, address)
	require.NoError(t, err)
	return outstanding.Rewards.AmountOf("uor")
}

// TestGasFeeSupernodesShareByPowerAndKeepCommission 捕获门槛误用自质押、
// 把普通节点或退出节点算入分母，以及把 Gas 留给标准全体节点分配等错误。
// 100 OR 净费应销毁 80 OR；合格 A/B 的权重 1:3，分别获得 5/15 OR。
func TestGasFeeSupernodesShareByPowerAndKeepCommission(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	// 创世后第 1 块产生的净手续费在第 2 块开始结算：合格节点应拿到 20%，
	// 不能因当前链 ID 或旧测试链的切换高度而把整笔手续费销毁。
	ctx = ctx.WithChainID("origins-dev-2").WithBlockHeight(2)
	a, voteA := gasFeeTestValidator(t, chain, ctx, 81, "102400000000000000000000000", 100)
	b, voteB := gasFeeTestValidator(t, chain, ctx, 82, "307200000000000000000000000", 300)
	below, voteBelow := gasFeeTestValidator(t, chain, ctx, 83, "102399999999999999999999999", 100)
	jailed, voteJailed := gasFeeTestValidator(t, chain, ctx, 84, "102400000000000000000000000", 100)
	jailed.Jailed = true
	require.NoError(t, chain.StakingKeeper.SetValidator(ctx, jailed))
	unbonding, voteUnbonding := gasFeeTestValidator(t, chain, ctx, 85, "102400000000000000000000000", 100)
	unbonding.Status = stakingtypes.Unbonding
	require.NoError(t, chain.StakingKeeper.SetValidator(ctx, unbonding))
	notInSet, _ := gasFeeTestValidator(t, chain, ctx, 86, "102400000000000000000000000", 100)
	// 现有 SDK 奖励规则并不按是否签了这一块再次筛选；Gas 使用同一规则，停机处罚继续交给 Slashing。
	voteB.BlockIdFlag = cmtproto.BlockIDFlagAbsent
	ctx = ctx.WithVoteInfos([]abci.VoteInfo{voteA, voteB, voteBelow, voteJailed, voteUnbonding})

	// A 的 Owner 仅持有 25% 质押，其余 75% 属于外部用户；合计达到门槛即可参加 Gas 分配。
	operatorA, err := chain.StakingKeeper.ValidatorAddressCodec().StringToBytes(a.OperatorAddress)
	require.NoError(t, err)
	owner := sdk.AccAddress(operatorA)
	delegator := sdk.AccAddress(bytesRepeatForAppTest(87))
	for _, item := range []struct {
		address sdk.AccAddress
		shares  math.LegacyDec
	}{
		{owner, a.DelegatorShares.QuoInt64(4)},
		{delegator, a.DelegatorShares.MulInt64(3).QuoInt64(4)},
	} {
		chain.AuthKeeper.SetAccount(ctx, chain.AuthKeeper.NewAccountWithAddress(ctx, item.address))
		require.NoError(t, chain.DistrKeeper.Hooks().BeforeDelegationCreated(ctx, item.address, operatorA))
		address, err := chain.AuthKeeper.AddressCodec().BytesToString(item.address)
		require.NoError(t, err)
		require.NoError(t, chain.StakingKeeper.SetDelegation(ctx, stakingtypes.NewDelegation(address, a.OperatorAddress, item.shares)))
		require.NoError(t, chain.DistrKeeper.Hooks().AfterDelegationModified(ctx, item.address, operatorA))
	}
	fee, ok := math.NewIntFromString("100000000000000000000")
	require.True(t, ok)
	fundGasFeeCollector(t, chain, ctx, fee)
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx))
	require.Equal(t, "20000000000000000000", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
	require.Equal(t, "5000000000000000000.000000000000000000", gasValidatorOutstanding(t, chain, ctx, a).String())
	require.Equal(t, "15000000000000000000.000000000000000000", gasValidatorOutstanding(t, chain, ctx, b).String())
	for _, excluded := range []stakingtypes.Validator{below, jailed, unbonding, notInSet} {
		require.True(t, gasValidatorOutstanding(t, chain, ctx, excluded).IsZero())
	}
	require.True(t, chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(authtypes.FeeCollectorName), "uor").IsZero())
	require.True(t, chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(ortokenomicstypes.ModuleName), "uor").IsZero())

	commission, err := chain.DistrKeeper.GetValidatorAccumulatedCommission(ctx, operatorA)
	require.NoError(t, err)
	require.Equal(t, "1000000000000000000.000000000000000000", commission.Commission.AmountOf("uor").String())
	// 走真实领奖路径：A 的 5 OR 中，1 OR 为佣金，4 OR 的 75% 即 3 OR 支付给外部委托人。
	ctx = ctx.WithBlockHeight(3)
	rewards, err := chain.DistrKeeper.WithdrawDelegationRewards(ctx, delegator, operatorA)
	require.NoError(t, err)
	require.Equal(t, "3000000000000000000", rewards.AmountOf("uor").String())
	require.Equal(t, rewards.AmountOf("uor"), chain.BankKeeper.GetBalance(ctx, delegator, "uor").Amount)
	withdrawn, err := chain.DistrKeeper.WithdrawValidatorCommission(ctx, operatorA)
	require.NoError(t, err)
	require.Equal(t, "1000000000000000000", withdrawn.AmountOf("uor").String())
}

// TestGasFeePendingPoolPaysLaterWithoutAnotherFee 验证没有合格节点时不多销毁，
// 后续即使没有新交易，也能释放已暂存的 20%，且再次执行不会重复记账。
func TestGasFeePendingPoolPaysLaterWithoutAnotherFee(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	validator, vote := gasFeeTestValidator(t, chain, ctx, 91, "102399999999999999999999999", 100)
	ctx = ctx.WithVoteInfos([]abci.VoteInfo{vote})
	fundGasFeeCollector(t, chain, ctx, math.NewInt(100))
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx))
	pool := authtypes.NewModuleAddress(ortokenomicstypes.ModuleName)
	require.Equal(t, "20", chain.BankKeeper.GetBalance(ctx, pool, "uor").Amount.String())
	require.True(t, gasValidatorOutstanding(t, chain, ctx, validator).IsZero())
	validator.Tokens = validator.Tokens.AddRaw(1)
	require.NoError(t, chain.StakingKeeper.SetValidator(ctx, validator))
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx.WithBlockHeight(3)))
	require.True(t, chain.BankKeeper.GetBalance(ctx, pool, "uor").IsZero())
	require.Equal(t, "20.000000000000000000", gasValidatorOutstanding(t, chain, ctx, validator).String())
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx.WithBlockHeight(4)))
	require.Equal(t, "20.000000000000000000", gasValidatorOutstanding(t, chain, ctx, validator).String())
	require.Equal(t, "20", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
}

// TestGasFeeIntegerDustCarriesToNextBlock 检查整数尾差有真实资金承接，
// 例如 26 uor 费销毁 20，剩余 6 按 1:3 分成 1/4，尾差 1 留待下次分配。
func TestGasFeeIntegerDustCarriesToNextBlock(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	a, voteA := gasFeeTestValidator(t, chain, ctx, 101, "102400000000000000000000000", 100)
	b, voteB := gasFeeTestValidator(t, chain, ctx, 102, "307200000000000000000000000", 300)
	ctx = ctx.WithVoteInfos([]abci.VoteInfo{voteA, voteB})
	fundGasFeeCollector(t, chain, ctx, math.NewInt(26))
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx))
	pool := authtypes.NewModuleAddress(ortokenomicstypes.ModuleName)
	require.Equal(t, "1", chain.BankKeeper.GetBalance(ctx, pool, "uor").Amount.String())
	require.Equal(t, "1.000000000000000000", gasValidatorOutstanding(t, chain, ctx, a).String())
	require.Equal(t, "4.000000000000000000", gasValidatorOutstanding(t, chain, ctx, b).String())
	fundGasFeeCollector(t, chain, ctx, math.NewInt(20))
	require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx.WithBlockHeight(3)))
	require.Equal(t, "1", chain.BankKeeper.GetBalance(ctx, pool, "uor").Amount.String())
	require.Equal(t, "2.000000000000000000", gasValidatorOutstanding(t, chain, ctx, a).String())
	require.Equal(t, "7.000000000000000000", gasValidatorOutstanding(t, chain, ctx, b).String())
	// 两次手续费共 46 uor，销毁 36，Distribution 实存 9，待分配 1，总量严格守恒。
	require.Equal(t, "10", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
	require.Equal(t, "9", chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(distrtypes.ModuleName), "uor").Amount.String())
}

// TestGasFeeSplitAppliesFromFirstBlock 验证分账属于链级规则，不依赖旧测试链的激活高度。
// 例如区块 1 收取 100 uor 净手续费时，也必须销毁 80 uor、暂存 20 uor；
// 后续高度和其他链 ID 的同一笔手续费必须得到完全相同的结果。
func TestGasFeeSplitAppliesFromFirstBlock(t *testing.T) {
	cases := []struct {
		name    string
		chainID string
		height  int64
	}{
		{name: "新创世首块", chainID: "origins-dev-2", height: 1},
		{name: "旧切换高度之前", chainID: "origins-dev-2", height: 6_801_999},
		{name: "旧切换高度", chainID: "origins-dev-2", height: 6_802_000},
		{name: "其他链首块", chainID: "another-test-chain", height: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			chain, ctx := gasFeeTestContext(t)
			ctx = ctx.WithChainID(testCase.chainID).WithBlockHeight(testCase.height)
			fundGasFeeCollector(t, chain, ctx, math.NewInt(100))
			require.NoError(t, chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx))
			pool := authtypes.NewModuleAddress(ortokenomicstypes.ModuleName)
			require.Equal(t, "20", chain.BankKeeper.GetBalance(ctx, pool, "uor").Amount.String())
			require.Equal(t, "20", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
		})
	}
}

// TestGasFeeAllocationFailureRollsBackMoneyAndEvents 捕获“先销毁转账、后记奖励失败”的部分写入。
// 故意损坏真实 SDK 奖励记录；失败后 100 uor 净费、供应和佣金都必须保持调用前状态。
func TestGasFeeAllocationFailureRollsBackMoneyAndEvents(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	validator, vote := gasFeeTestValidator(t, chain, ctx, 111, "102400000000000000000000000", 100)
	ctx = ctx.WithVoteInfos([]abci.VoteInfo{vote})
	operator, err := chain.StakingKeeper.ValidatorAddressCodec().StringToBytes(validator.OperatorAddress)
	require.NoError(t, err)
	// SDK 把缺失 protobuf 记录解码成零值而不报错，必须注入非法编码才能可靠复现实际记账失败。
	ctx.KVStore(chain.GetKey(distrtypes.StoreKey)).Set(distrtypes.GetValidatorCurrentRewardsKey(operator), []byte{0xff})
	fundGasFeeCollector(t, chain, ctx, math.NewInt(100))
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	err = chain.OrtokenomicsKeeper.BurnCollectedGasFees(ctx)
	require.ErrorContains(t, err, "allocate supernode gas fee reward")
	require.Equal(t, "100", chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(authtypes.FeeCollectorName), "uor").Amount.String())
	require.Equal(t, "100", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
	require.True(t, chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(ortokenomicstypes.ModuleName), "uor").IsZero())
	require.True(t, chain.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(distrtypes.ModuleName), "uor").IsZero())
	commission, err := chain.DistrKeeper.GetValidatorAccumulatedCommission(ctx, operator)
	require.NoError(t, err)
	require.True(t, commission.Commission.IsZero())
	require.Empty(t, ctx.EventManager().Events())
}

// TestGasFeePausedMintStillDistributes 验证管理员暂停的是新增发行，已有 Gas 收入仍按已确认比例分账。
func TestGasFeePausedMintStillDistributes(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	validator, vote := gasFeeTestValidator(t, chain, ctx, 121, "102400000000000000000000000", 100)
	ctx = ctx.WithVoteInfos([]abci.VoteInfo{vote})
	params := ortokenomicstypes.DefaultParams()
	params.Paused = true
	require.NoError(t, chain.OrtokenomicsKeeper.Params.Set(ctx, params))
	fundGasFeeCollector(t, chain, ctx, math.NewInt(100))
	require.NoError(t, chain.OrtokenomicsKeeper.ProcessBlock(ctx))
	require.Equal(t, "20", chain.BankKeeper.GetSupply(ctx, "uor").Amount.String())
	require.Equal(t, "20.000000000000000000", gasValidatorOutstanding(t, chain, ctx, validator).String())
}
