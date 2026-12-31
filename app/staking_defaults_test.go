package app

import (
	"testing"
	"time"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	ortokenomicskeeper "orchain/x/ortokenomics/keeper"
	ortokenomicstypes "orchain/x/ortokenomics/types"
)

// TestTokenomicsUpdateKeepsExistingUnbondingDeadlineAndCommission 使用真实 Keeper 和资金账本，
// 验证在线切换后新解押等待 24 小时、旧解押仍按 1 秒到期，且已有验证者的 20% 佣金不变。
func TestTokenomicsUpdateKeepsExistingUnbondingDeadlineAndCommission(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	validator, _ := gasFeeTestValidator(t, chain, ctx, 131, "1000", 1)
	operator, err := chain.StakingKeeper.ValidatorAddressCodec().StringToBytes(validator.OperatorAddress)
	require.NoError(t, err)
	delegator := sdk.AccAddress(bytesRepeatForAppTest(132))
	chain.AuthKeeper.SetAccount(ctx, chain.AuthKeeper.NewAccountWithAddress(ctx, delegator))
	admin := delegator.String()
	require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, admin))
	stakingParams := stakingtypes.DefaultParams()
	stakingParams.BondDenom = "uor"
	require.NoError(t, chain.StakingKeeper.SetParams(ctx, stakingParams))
	server := ortokenomicskeeper.NewMsgServerImpl(chain.OrtokenomicsKeeper)
	params := ortokenomicstypes.DefaultParams()
	params.CommissionDefault = "0.200000000000000000"
	params.UnbondingSeconds = 1
	_, err = server.UpdateParams(ctx, &ortokenomicstypes.MsgUpdateParams{Authority: admin, Params: params})
	require.NoError(t, err)

	// 仅使用测试缓存中的 100 uor 资金：委托后拆成两笔各 10 uor 的解押，观察真实可用余额。
	coins := sdk.NewCoins(sdk.NewInt64Coin("uor", 100))
	require.NoError(t, chain.BankKeeper.MintCoins(ctx, ortokenomicstypes.ModuleName, coins))
	require.NoError(t, chain.BankKeeper.SendCoinsFromModuleToAccount(ctx, ortokenomicstypes.ModuleName, delegator, coins))
	_, err = chain.StakingKeeper.Delegate(ctx, delegator, math.NewInt(100), stakingtypes.Unbonded, validator, true)
	require.NoError(t, err)
	oldDeadline, _, err := chain.StakingKeeper.Undelegate(ctx, delegator, operator, math.LegacyNewDec(10))
	require.NoError(t, err)
	require.Equal(t, ctx.BlockTime().Add(time.Second), oldDeadline)

	params.CommissionDefault = "0.300000000000000000"
	params.UnbondingSeconds = 86_400
	_, err = server.UpdateParams(ctx, &ortokenomicstypes.MsgUpdateParams{Authority: admin, Params: params})
	require.NoError(t, err)
	newDeadline, _, err := chain.StakingKeeper.Undelegate(ctx, delegator, operator, math.LegacyNewDec(10))
	require.NoError(t, err)
	require.Equal(t, ctx.BlockTime().Add(24*time.Hour), newDeadline)
	storedValidator, err := chain.StakingKeeper.GetValidator(ctx, operator)
	require.NoError(t, err)
	require.Equal(t, "0.200000000000000000", storedValidator.Commission.Rate.String())

	// 到旧期限仅退旧记录；到新期限前一纳秒仍不退新记录，期限到达才释放剩余 10 uor。
	_, err = chain.StakingKeeper.CompleteUnbonding(ctx.WithBlockTime(oldDeadline), delegator, operator)
	require.NoError(t, err)
	require.Equal(t, "10", chain.BankKeeper.GetBalance(ctx, delegator, "uor").Amount.String())
	_, err = chain.StakingKeeper.CompleteUnbonding(ctx.WithBlockTime(newDeadline.Add(-time.Nanosecond)), delegator, operator)
	require.NoError(t, err)
	require.Equal(t, "10", chain.BankKeeper.GetBalance(ctx, delegator, "uor").Amount.String())
	_, err = chain.StakingKeeper.CompleteUnbonding(ctx.WithBlockTime(newDeadline), delegator, operator)
	require.NoError(t, err)
	require.Equal(t, "20", chain.BankKeeper.GetBalance(ctx, delegator, "uor").Amount.String())
}
