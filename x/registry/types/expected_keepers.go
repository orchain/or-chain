package types

import (
	"context"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// AuthKeeper 定义本模块依赖的 Auth 模块接口。
// expected_keepers 只声明本模块真正用到的方法，避免 keeper 层直接依赖完整外部模块实现。
type AuthKeeper interface {
	AddressCodec() address.Codec
	GetAccount(context.Context, sdk.AccAddress) sdk.AccountI // 仅用于模拟测试。
	// 从 account 模块引入的方法应在这里声明。
}

// BankKeeper 定义本模块依赖的 Bank 模块接口。
// Registry 当前不直接转账，保留该接口主要是 Ignite 模块模板和模拟测试装配需要。
type BankKeeper interface {
	SpendableCoins(context.Context, sdk.AccAddress) sdk.Coins
	// 从 bank 模块引入的方法应在这里声明。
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
