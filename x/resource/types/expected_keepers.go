package types

import (
	"context"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// AuthKeeper 定义本模块依赖的 Auth 模块接口。
// Resource 当前业务逻辑较独立，只保留模拟测试和地址 codec 需要的最小接口。
type AuthKeeper interface {
	AddressCodec() address.Codec
	GetAccount(context.Context, sdk.AccAddress) sdk.AccountI // 仅用于模拟测试。
	// 从 account 模块引入的方法应在这里声明。
}

// BankKeeper 定义本模块依赖的 Bank 模块接口。
// 创建租约时把 lessee 的全额预付款转入 Resource 模块账户；激活时整笔转给 Lease.payee，
// 激活前取消、失败或超时时整笔退回 lessee。
type BankKeeper interface {
	SpendableCoins(context.Context, sdk.AccAddress) sdk.Coins
	GetBalance(context.Context, sdk.AccAddress, string) sdk.Coin
	SendCoinsFromAccountToModule(context.Context, sdk.AccAddress, string, sdk.Coins) error
	SendCoinsFromModuleToAccount(context.Context, string, sdk.AccAddress, sdk.Coins) error
}

// ParamSubspace 定义参数模块需要的 Subspace 接口。
type ParamSubspace interface {
	Get(context.Context, []byte, interface{})
	Set(context.Context, []byte, interface{})
}

// AdminKeeper 只暴露当前 Admin 的身份校验，不允许业务模块改写管理员或访问其余经济状态。
// 实际实现由 Tokenomics Keeper 注入，确保 Admin 交接后所有参数入口同步生效。
type AdminKeeper interface {
	RequireAdmin(context.Context, string) error
}
