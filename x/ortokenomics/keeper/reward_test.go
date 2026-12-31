package keeper

import (
	"context"
	"errors"
	"testing"
	"time"

	"cosmossdk.io/core/address"
	"cosmossdk.io/math"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"orchain/x/ortokenomics/types"
)

// rewardBankKeeper 记录逐区块奖励与 Gas 分账的资金流向；真实 SDK 佣金与提现另由 app 集成测试验证。
type rewardBankKeeper struct {
	// SDK 0.54 从 Bank 读取质押池余额；测试也使用同一资金来源。
	bonded       math.Int
	bondDenom    string
	supply       math.Int
	minted       math.Int
	feeCollector math.Int
	// pendingGas 是奖励模块实际保管的余额，包括尚未分配的 Gas；Mint 后立即转出的新币也经过此账户。
	pendingGas  math.Int
	otherFee    math.Int
	burned      math.Int
	otherBurned math.Int
	burnCalls   int
	burnErr     error
}

func (b *rewardBankKeeper) GetSupply(_ context.Context, denom string) sdk.Coin {
	return sdk.NewCoin(denom, b.supply)
}

func (b *rewardBankKeeper) MintCoins(_ context.Context, moduleName string, coins sdk.Coins) error {
	amount := coins.AmountOf(types.DefaultParams().MintDenom)
	b.supply = b.supply.Add(amount)
	b.minted = b.minted.Add(amount)
	b.pendingGas = b.pendingGas.Add(amount)
	return nil
}

func (b *rewardBankKeeper) SendCoinsFromModuleToModule(_ context.Context, sender, recipient string, coins sdk.Coins) error {
	// 完整模拟来源扣款和接收方入账，使“不把 20% Gas 留给普通节点”的资金守恒断言有意义。
	amount := coins.AmountOf(types.DefaultParams().MintDenom)
	if sender == types.ModuleName && recipient == authtypes.FeeCollectorName {
		b.pendingGas = b.pendingGas.Sub(amount)
		b.feeCollector = b.feeCollector.Add(amount)
	}
	if sender == authtypes.FeeCollectorName && recipient == types.ModuleName {
		b.feeCollector = b.feeCollector.Sub(amount)
		b.pendingGas = b.pendingGas.Add(amount)
	}
	return nil
}

func (b *rewardBankKeeper) GetBalance(_ context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
	if addr.Equals(authtypes.NewModuleAddress(stakingtypes.BondedPoolName)) && denom == b.bondDenom {
		return sdk.NewCoin(denom, b.bonded)
	}
	if addr.Equals(authtypes.NewModuleAddress(types.ModuleName)) && denom == types.DefaultParams().MintDenom {
		return sdk.NewCoin(denom, b.pendingGas)
	}
	if addr.Equals(authtypes.NewModuleAddress(authtypes.FeeCollectorName)) {
		if denom == types.DefaultParams().MintDenom {
			return sdk.NewCoin(denom, b.feeCollector)
		}
		if denom == "uother" {
			return sdk.NewCoin(denom, b.otherFee)
		}
	}
	return sdk.NewCoin(denom, math.ZeroInt())
}

func (b *rewardBankKeeper) BurnCoins(_ context.Context, moduleName string, coins sdk.Coins) error {
	b.burnCalls++
	if b.burnErr != nil {
		return b.burnErr
	}
	if moduleName == authtypes.FeeCollectorName {
		amount := coins.AmountOf(types.DefaultParams().MintDenom)
		b.feeCollector = b.feeCollector.Sub(amount)
		b.burned = b.burned.Add(amount)
		otherAmount := coins.AmountOf("uother")
		b.otherFee = b.otherFee.Sub(otherAmount)
		b.otherBurned = b.otherBurned.Add(otherAmount)
		b.supply = b.supply.Sub(amount)
	}
	return nil
}

type rewardStakingKeeper struct {
	params         stakingtypes.Params
	validatorCodec address.Codec
	undelegated    math.LegacyDec
	// delegationErr 和 undelegateErr 只用于复现真实 Staking Keeper 的用户可触发错误：
	// 委托可能在预约到期前已经不存在，待解质押记录也可能暂时达到 SDK 上限。
	delegationErr error
	undelegateErr error
}

func (s rewardStakingKeeper) GetParams(context.Context) (stakingtypes.Params, error) {
	return s.params, nil
}

func (s *rewardStakingKeeper) SetParams(_ context.Context, params stakingtypes.Params) error {
	s.params = params
	return nil
}

func (s rewardStakingKeeper) ValidatorAddressCodec() address.Codec { return s.validatorCodec }

func (s rewardStakingKeeper) GetValidator(_ context.Context, valAddr sdk.ValAddress) (stakingtypes.Validator, error) {
	return stakingtypes.Validator{OperatorAddress: valAddr.String()}, nil
}

// GetValidatorByConsAddr 不为纯发行测试伪造共识验证人；Gas 节点筛选由真实 Staking 集成测试覆盖。
func (s rewardStakingKeeper) GetValidatorByConsAddr(context.Context, sdk.ConsAddress) (stakingtypes.Validator, error) {
	return stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound
}

// rewardDistributionKeeper 防止纯发行测试意外走入未经构造的 Gas 分配路径。
type rewardDistributionKeeper struct{}

func (rewardDistributionKeeper) AllocateTokensToValidator(context.Context, stakingtypes.ValidatorI, sdk.DecCoins) error {
	return errors.New("纯发行测试不应分配超级节点 Gas 奖励")
}

func (s rewardStakingKeeper) GetDelegation(_ context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress) (stakingtypes.Delegation, error) {
	if s.delegationErr != nil {
		return stakingtypes.Delegation{}, s.delegationErr
	}
	return stakingtypes.Delegation{DelegatorAddress: delAddr.String(), ValidatorAddress: valAddr.String(), Shares: math.LegacyNewDec(100)}, nil
}

func (s *rewardStakingKeeper) Undelegate(_ context.Context, _ sdk.AccAddress, _ sdk.ValAddress, shares math.LegacyDec) (time.Time, math.Int, error) {
	if s.undelegateErr != nil {
		return time.Time{}, math.Int{}, s.undelegateErr
	}
	s.undelegated = shares
	return time.Time{}, math.NewInt(100), nil
}

type rewardFixture struct {
	ctx      sdk.Context
	keeper   Keeper
	bank     *rewardBankKeeper
	staking  *rewardStakingKeeper
	slashing *rewardSlashingKeeper
	upgrade  *rewardUpgradeKeeper
}

type rewardSlashingKeeper struct{ params slashingtypes.Params }

func (s rewardSlashingKeeper) GetParams(context.Context) (slashingtypes.Params, error) {
	return s.params, nil
}
func (s *rewardSlashingKeeper) SetParams(_ context.Context, params slashingtypes.Params) error {
	s.params = params
	return nil
}

type rewardUpgradeKeeper struct {
	plan    upgradetypes.Plan
	cleared bool
}

func (u *rewardUpgradeKeeper) ScheduleUpgrade(_ context.Context, plan upgradetypes.Plan) error {
	u.plan = plan
	u.cleared = false
	return nil
}
func (u *rewardUpgradeKeeper) ClearUpgradePlan(context.Context) error {
	u.cleared = true
	return nil
}

func newRewardFixture(t *testing.T) rewardFixture {
	t.Helper()
	encCfg := moduletestutil.MakeTestEncodingConfig()
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, storetypes.NewTransientStoreKey("transient_test")).Ctx
	bank := &rewardBankKeeper{
		bonded:       mustInt(t, types.DefaultParams().StakeUnitUor),
		bondDenom:    stakingtypes.DefaultParams().BondDenom,
		supply:       ySupply(),
		minted:       math.ZeroInt(),
		feeCollector: math.ZeroInt(),
		pendingGas:   math.ZeroInt(),
		otherFee:     math.ZeroInt(),
		burned:       math.ZeroInt(),
		otherBurned:  math.ZeroInt(),
	}
	staking := &rewardStakingKeeper{
		params:         stakingtypes.DefaultParams(),
		validatorCodec: addresscodec.NewBech32Codec("originsvaloper"),
	}
	slashing := &rewardSlashingKeeper{params: slashingtypes.DefaultParams()}
	upgrade := &rewardUpgradeKeeper{}
	k := NewKeeper(storeService, encCfg.Codec, addresscodec.NewBech32Codec("origins"), bank, staking, rewardDistributionKeeper{}, slashing, upgrade)
	require.NoError(t, k.Params.Set(ctx, types.DefaultParams()))
	require.NoError(t, k.Admin.Set(ctx, "origins1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq3xueyj"))
	require.NoError(t, k.PendingAdmin.Set(ctx, ""))
	require.NoError(t, k.RewardState.Set(ctx, types.DefaultGenesis().RewardState))
	return rewardFixture{ctx: ctx, keeper: k, bank: bank, staking: staking, slashing: slashing, upgrade: upgrade}
}

// TestBurnCollectedGasFeesBurnsEightyPercent 验证净 Gas 费只销毁 80%，其他资产不受影响。
// 例如 3 OR 手续费必须销毁 2.4 OR，而不能再像旧规则那样全部销毁。
func TestBurnCollectedGasFeesBurnsEightyPercent(t *testing.T) {
	f := newRewardFixture(t)
	threeOR := math.NewInt(3_000_000_000_000_000_000)
	f.bank.feeCollector = threeOR
	f.bank.otherFee = math.NewInt(99)

	require.NoError(t, f.keeper.BurnCollectedGasFees(f.ctx))
	require.Equal(t, math.NewInt(2_400_000_000_000_000_000), f.bank.burned)
	require.Equal(t, math.NewInt(600_000_000_000_000_000), f.bank.pendingGas, "没有合格节点时剩余 20% 必须保管在奖励模块")
	require.True(t, f.bank.feeCollector.IsZero())
	require.Equal(t, math.NewInt(99), f.bank.otherFee, "非 uor 余额不得被 Gas 销毁逻辑处理")
	require.True(t, f.bank.otherBurned.IsZero())
	require.Equal(t, 1, f.bank.burnCalls)
	require.Equal(t, "ortokenomics_gas_fee_burned", f.ctx.EventManager().Events()[0].Type)
}

// TestProcessBlockBurnsPreviousFeesBeforeAddingReward 防止本块增发奖励被当成 Gas 再次销毁。
func TestProcessBlockBurnsPreviousFeesBeforeAddingReward(t *testing.T) {
	f := newRewardFixture(t)
	start := time.Unix(1_800_000_000, 0)
	require.NoError(t, f.keeper.ProcessBlock(f.ctx.WithBlockTime(start)), "首块只初始化奖励时间游标")

	threeOR := math.NewInt(3_000_000_000_000_000_000)
	f.bank.feeCollector = threeOR
	require.NoError(t, f.keeper.ProcessBlock(f.ctx.WithBlockTime(start.Add(time.Second))))

	require.Equal(t, math.NewInt(2_400_000_000_000_000_000), f.bank.burned)
	require.True(t, f.bank.minted.IsPositive())
	require.Equal(t, f.bank.minted, f.bank.feeCollector, "FeeCollector 最终只能留下本块增发奖励，不能混入上一块 Gas 费")
	require.Equal(t, math.NewInt(600_000_000_000_000_000), f.bank.pendingGas, "增发转出后必须完整保留待分配 Gas")
}

func TestBurnCollectedGasFeesSkipsEmptyCollector(t *testing.T) {
	f := newRewardFixture(t)

	require.NoError(t, f.keeper.BurnCollectedGasFees(f.ctx))
	require.Zero(t, f.bank.burnCalls, "零手续费时不应发起空销毁")
}

func TestProcessBlockStopsBeforeRewardWhenFeeBurnFails(t *testing.T) {
	f := newRewardFixture(t)
	// 使用 5 uor 保证按 80% 取整后确实发生销毁，避免 1 uor 的整数尾差绕过故障路径。
	f.bank.feeCollector = math.NewInt(5)
	f.bank.burnErr = errors.New("模拟销毁失败")

	err := f.keeper.ProcessBlock(f.ctx.WithBlockTime(time.Unix(1_800_000_000, 0)))
	require.ErrorContains(t, err, "burn collected gas fees")
	require.True(t, f.bank.minted.IsZero(), "销毁失败后不得继续增发区块奖励")
}

func TestProcessBlockRewardsInitializesThenMintsToFeeCollector(t *testing.T) {
	f := newRewardFixture(t)
	start := time.Unix(1_800_000_000, 0)

	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start)))
	require.True(t, f.bank.minted.IsZero(), "首块只能建立共识时间游标")

	for second := 1; second <= 192; second++ {
		require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(time.Duration(second)*time.Second))))
	}
	expected := mustInt(t, types.DefaultParams().BaseEpochRewardUor)
	require.Equal(t, expected, f.bank.minted)
	require.Equal(t, expected, f.bank.feeCollector)
}

func TestProcessBlockRewardsDoesNotBackfillPauseOrLongDowntime(t *testing.T) {
	f := newRewardFixture(t)
	start := time.Unix(1_800_000_000, 0)
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start)))

	params := types.DefaultParams()
	params.Paused = true
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(time.Second))))
	params.Paused = false
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(2*time.Second))))
	require.True(t, f.bank.minted.IsZero(), "暂停恢复首块不补发")

	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(202*time.Second))))
	require.True(t, f.bank.minted.IsZero(), "停机超过一个奖励周期不补发")
}

func TestProcessBlockRewardsHonorsAnnualMintCap(t *testing.T) {
	f := newRewardFixture(t)
	start := time.Unix(1_800_000_000, 0)
	params := types.DefaultParams()
	params.AnnualMintCap = "0.000000000000000001"
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start)))
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(time.Second))))
	// 年初供应为 1000 亿 OR；1e-18 上限恰好只允许新增 1000 亿 uor。
	expectedCap := math.NewInt(100_000_000_000)
	require.Equal(t, expectedCap, f.bank.minted)
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(2*time.Second))))
	require.Equal(t, expectedCap, f.bank.minted, "额度耗尽后不得再增发")
}

func TestProcessBlockRewardsSkipsZeroStakeAndTimeRollback(t *testing.T) {
	f := newRewardFixture(t)
	start := time.Unix(1_800_000_000, 0)
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start)))
	f.bank.bonded = math.ZeroInt()
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(time.Second))))
	require.NoError(t, f.keeper.ProcessBlockRewards(f.ctx.WithBlockTime(start.Add(-time.Second))))
	require.True(t, f.bank.minted.IsZero())
}

func ySupply() math.Int {
	// 1000 亿 OR × 1e18 uor/OR。
	value, _ := math.NewIntFromString("100000000000000000000000000000")
	return value
}

func mustInt(t *testing.T, value string) math.Int {
	t.Helper()
	parsed, ok := math.NewIntFromString(value)
	require.True(t, ok)
	return parsed
}
