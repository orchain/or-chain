package types

import (
	"fmt"
	"strings"
	"time"

	"cosmossdk.io/math"
)

const (
	// 所有 OR 金额统一使用 18 位精度的最小单位 uor，避免共识路径使用浮点数。
	defaultMintDenom                    = "uor"
	defaultStakeUnitUor                 = "1024000000000000000000000"
	defaultBaseEpochRewardUor           = "129526892960497000000"
	defaultMinValidatorSelfBondUor      = "1024000000000000000000000"
	defaultPublicDelegationThresholdUor = "10240000000000000000000000"
	// Cosmos SDK 的验证者佣金更新规则本身要求两次更新至少相隔 24 小时；本模块允许管理员延长但不能绕过该底线。
	minimumCommissionUpdateSeconds uint64 = 86_400
	// Go time.Duration 的最大整秒值；链上秒参数超过它会在转换时溢出。
	maxDurationSeconds uint64 = uint64((1<<63 - 1) / int64(time.Second))
)

// DefaultParams 返回协议规定的 OR Tokenomics 初始参数。
// 参数保存在链上，后续可由 Admin 交易调整，因此这些值不是写死的永久规则。
func DefaultParams() Params {
	return Params{
		MintDenom:                    defaultMintDenom,
		RewardEpochSeconds:           192,
		StakeUnitUor:                 defaultStakeUnitUor,
		BaseEpochRewardUor:           defaultBaseEpochRewardUor,
		RewardMultiplier:             "1.000000000000000000",
		AnnualMintCap:                "0.080000000000000000",
		MinValidatorSelfBondUor:      defaultMinValidatorSelfBondUor,
		PublicDelegationThresholdUor: defaultPublicDelegationThresholdUor,
		CommissionMin:                "0.100000000000000000",
		CommissionMax:                "0.300000000000000000",
		// CommissionDefault 是官方客户端和节点部署工具的建议初始值；链上 MsgCreateValidator
		// 仍允许 Validator 在 CommissionMin～CommissionMax 范围内选择初始佣金。
		CommissionDefault:       "0.300000000000000000",
		CommissionUpdateSeconds: 7 * 24 * 60 * 60,
		CommissionMaxChange:     "0.020000000000000000",
		// 新增解押按交易入块时间等待 24 小时，已有队列的到期时间不重算。
		UnbondingSeconds: 24 * 60 * 60,
		MaxValidators:    1_000,
		Paused:           false,
	}
}

// Validate 校验所有会进入共识计算的经济参数，防止无效参数造成停链或错误增发。
func (p Params) Validate() error {
	if strings.TrimSpace(p.MintDenom) != defaultMintDenom {
		return fmt.Errorf("mint_denom must be %q", defaultMintDenom)
	}
	if p.RewardEpochSeconds == 0 {
		return fmt.Errorf("reward_epoch_seconds must be positive")
	}
	if p.RewardEpochSeconds > maxDurationSeconds {
		return fmt.Errorf("reward_epoch_seconds exceeds supported duration")
	}

	stakeUnit, err := positiveInt("stake_unit_uor", p.StakeUnitUor)
	if err != nil {
		return err
	}
	if _, err = nonNegativeInt("base_epoch_reward_uor", p.BaseEpochRewardUor); err != nil {
		return err
	}
	minimumSelfBond, err := positiveInt("min_validator_self_bond_uor", p.MinValidatorSelfBondUor)
	if err != nil {
		return err
	}
	publicThreshold, err := positiveInt("public_delegation_threshold_uor", p.PublicDelegationThresholdUor)
	if err != nil {
		return err
	}
	if publicThreshold.LT(stakeUnit) || publicThreshold.LT(minimumSelfBond) {
		return fmt.Errorf("public_delegation_threshold_uor must not be less than stake_unit_uor or min_validator_self_bond_uor")
	}

	zero, one := math.LegacyZeroDec(), math.LegacyOneDec()
	multiplier, err := decimalInRange("reward_multiplier", p.RewardMultiplier, zero, nil)
	if err != nil {
		return err
	}
	_ = multiplier // 这里只需要完成格式和非负校验，实际计算由 keeper 使用。
	if _, err = decimalInRange("annual_mint_cap", p.AnnualMintCap, zero, &one); err != nil {
		return err
	}

	commissionMin, err := decimalInRange("commission_min", p.CommissionMin, zero, &one)
	if err != nil {
		return err
	}
	commissionMax, err := decimalInRange("commission_max", p.CommissionMax, zero, &one)
	if err != nil {
		return err
	}
	commissionDefault, err := decimalInRange("commission_default", p.CommissionDefault, zero, &one)
	if err != nil {
		return err
	}
	if commissionMin.GT(commissionMax) {
		return fmt.Errorf("commission_min must not exceed commission_max")
	}
	if commissionDefault.LT(commissionMin) || commissionDefault.GT(commissionMax) {
		return fmt.Errorf("commission_default must be within commission_min and commission_max")
	}
	if p.CommissionUpdateSeconds < minimumCommissionUpdateSeconds {
		return fmt.Errorf("commission_update_seconds must be at least %d", minimumCommissionUpdateSeconds)
	}
	if p.CommissionUpdateSeconds > maxDurationSeconds {
		return fmt.Errorf("commission_update_seconds exceeds supported duration")
	}
	if _, err = decimalInRange("commission_max_change", p.CommissionMaxChange, zero, &one); err != nil {
		return err
	}
	if p.UnbondingSeconds == 0 {
		return fmt.Errorf("unbonding_seconds must be positive")
	}
	if p.UnbondingSeconds > maxDurationSeconds {
		return fmt.Errorf("unbonding_seconds exceeds supported duration")
	}
	if p.MaxValidators == 0 {
		return fmt.Errorf("max_validators must be positive")
	}
	return nil
}

// positiveInt 解析必须大于零的链上整数参数。
func positiveInt(name, value string) (math.Int, error) {
	parsed, err := nonNegativeInt(name, value)
	if err != nil {
		return math.Int{}, err
	}
	if parsed.IsZero() {
		return math.Int{}, fmt.Errorf("%s must be positive", name)
	}
	return parsed, nil
}

// nonNegativeInt 只接受规范的十进制非负整数，禁止负数和非法字符串进入状态。
func nonNegativeInt(name, value string) (math.Int, error) {
	parsed, ok := math.NewIntFromString(value)
	if !ok || parsed.IsNil() {
		return math.Int{}, fmt.Errorf("%s must be a base-10 integer", name)
	}
	if parsed.IsNegative() {
		return math.Int{}, fmt.Errorf("%s must not be negative", name)
	}
	return parsed, nil
}

// decimalInRange 解析 SDK 的定点小数，并按需校验闭区间上界。
func decimalInRange(name, value string, minimum math.LegacyDec, maximum *math.LegacyDec) (math.LegacyDec, error) {
	parsed, err := math.LegacyNewDecFromStr(value)
	if err != nil {
		return math.LegacyDec{}, fmt.Errorf("%s must be a decimal: %w", name, err)
	}
	if parsed.LT(minimum) {
		return math.LegacyDec{}, fmt.Errorf("%s must not be less than %s", name, minimum)
	}
	if maximum != nil && parsed.GT(*maximum) {
		return math.LegacyDec{}, fmt.Errorf("%s must not exceed %s", name, *maximum)
	}
	return parsed, nil
}
