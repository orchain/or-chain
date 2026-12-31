package types

import (
	"fmt"
	"strings"
)

// DefaultGenesis 返回模块的安全默认状态。
// Admin 必须在创世文件中显式填写，避免误把一个未知地址写成永久超级管理员。
func DefaultGenesis() *GenesisState {
	return &GenesisState{
		Params:         DefaultParams(),
		RewardState:    RewardState{YearStartSupplyUor: "0", MintedThisYearUor: "0", Remainder: "0"},
		ScheduledExits: []ScheduledExit{},
	}
}

// Validate 校验可以不依赖应用地址编解码器完成的 Genesis 不变量。
// origins 地址的校验在 InitGenesis 中使用应用 addressCodec 完成，避免 types 包绑定全局地址前缀。
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(gs.Admin) == "" {
		return fmt.Errorf("admin cannot be empty")
	}
	if gs.PendingAdmin == gs.Admin && gs.PendingAdmin != "" {
		return fmt.Errorf("pending_admin must differ from admin")
	}
	if gs.RewardState.LastRewardTimeUnixNano < 0 {
		return fmt.Errorf("last_reward_time_unix_nano must not be negative")
	}
	if gs.RewardState.CurrentYearStartUnix < 0 {
		return fmt.Errorf("current_year_start_unix must not be negative")
	}
	if _, err := nonNegativeInt("year_start_supply_uor", gs.RewardState.YearStartSupplyUor); err != nil {
		return err
	}
	if _, err := nonNegativeInt("minted_this_year_uor", gs.RewardState.MintedThisYearUor); err != nil {
		return err
	}
	if _, err := nonNegativeInt("remainder", gs.RewardState.Remainder); err != nil {
		return err
	}

	seenValidators := make(map[string]struct{}, len(gs.ScheduledExits))
	for _, exit := range gs.ScheduledExits {
		if strings.TrimSpace(exit.Owner) == "" || strings.TrimSpace(exit.ValidatorAddress) == "" {
			return fmt.Errorf("scheduled exit owner and validator_address cannot be empty")
		}
		if exit.ExitHeight <= 0 {
			return fmt.Errorf("scheduled exit height must be positive")
		}
		if _, exists := seenValidators[exit.ValidatorAddress]; exists {
			return fmt.Errorf("duplicated scheduled exit for validator %s", exit.ValidatorAddress)
		}
		seenValidators[exit.ValidatorAddress] = struct{}{}
	}
	return nil
}
