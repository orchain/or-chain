package app

import (
	"errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

var _ authtypes.GenesisAccount = (*GenesisAccount)(nil)

// GenesisAccount 实现 GenesisAccount 接口，用于在 genesis 中声明模拟账户。
type GenesisAccount struct {
	*authtypes.BaseAccount

	// vesting account fields 保存 vesting 账户在 genesis 中的锁仓信息。
	OriginalVesting  sdk.Coins `json:"original_vesting" yaml:"original_vesting"`   // 初始化时的全部锁仓代币。
	DelegatedFree    sdk.Coins `json:"delegated_free" yaml:"delegated_free"`       // 委托时已解锁部分的委托代币。
	DelegatedVesting sdk.Coins `json:"delegated_vesting" yaml:"delegated_vesting"` // 委托时仍在锁仓中的委托代币。
	StartTime        int64     `json:"start_time" yaml:"start_time"`               // 锁仓开始时间，Unix 秒。
	EndTime          int64     `json:"end_time" yaml:"end_time"`                   // 锁仓结束时间，Unix 秒。

	// module account fields 保存模块账户名称和权限。
	ModuleName        string   `json:"module_name" yaml:"module_name"`               // 模块账户名称。
	ModulePermissions []string `json:"module_permissions" yaml:"module_permissions"` // 模块账户权限列表。
}

// Validate 校验 vesting 账户和模块账户参数是否有效。
func (sga GenesisAccount) Validate() error {
	if !sga.OriginalVesting.IsZero() {
		if sga.StartTime >= sga.EndTime {
			return errors.New("vesting start-time cannot be before end-time")
		}
	}

	if sga.ModuleName != "" {
		ma := authtypes.ModuleAccount{
			BaseAccount: sga.BaseAccount, Name: sga.ModuleName, Permissions: sga.ModulePermissions,
		}
		if err := ma.Validate(); err != nil {
			return err
		}
	}

	return sga.BaseAccount.Validate()
}
