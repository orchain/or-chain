package types

import (
	"context"
	"time"

	"cosmossdk.io/core/address"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// BankKeeper 是奖励模块实际使用的最小银行能力集合。
type BankKeeper interface {
	GetSupply(ctx context.Context, denom string) sdk.Coin
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	MintCoins(ctx context.Context, moduleName string, coins sdk.Coins) error
	BurnCoins(ctx context.Context, moduleName string, coins sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, coins sdk.Coins) error
}

// SlashingKeeper 允许 Admin 通过本模块更新标准处罚参数。
type SlashingKeeper interface {
	GetParams(ctx context.Context) (slashingtypes.Params, error)
	SetParams(ctx context.Context, params slashingtypes.Params) error
}

// UpgradeKeeper 复用标准 x/upgrade 的计划存储和执行流程。
type UpgradeKeeper interface {
	ScheduleUpgrade(ctx context.Context, plan upgradetypes.Plan) error
	ClearUpgradePlan(ctx context.Context) error
}

// DistributionKeeper 复用 SDK 原有佣金、委托奖励和未领取负债账本。
// 本模块只选择合格节点和计算其份额，不另写一套佣金或领奖规则。
type DistributionKeeper interface {
	AllocateTokensToValidator(ctx context.Context, validator stakingtypes.ValidatorI, tokens sdk.DecCoins) error
}

// StakingKeeper 提供全网质押以及按上一块共识地址核对超级节点的能力。
type StakingKeeper interface {
	GetParams(ctx context.Context) (stakingtypes.Params, error)
	SetParams(ctx context.Context, params stakingtypes.Params) error
	ValidatorAddressCodec() address.Codec
	GetValidator(ctx context.Context, valAddr sdk.ValAddress) (stakingtypes.Validator, error)
	GetValidatorByConsAddr(ctx context.Context, consAddr sdk.ConsAddress) (stakingtypes.Validator, error)
	GetDelegation(ctx context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress) (stakingtypes.Delegation, error)
	Undelegate(ctx context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress, shares math.LegacyDec) (time.Time, math.Int, error)
}
