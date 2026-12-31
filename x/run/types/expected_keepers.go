package types

import (
	"context"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"

	registrytypes "orchain/x/registry/types"
)

// AuthKeeper 定义本模块依赖的 Auth 模块接口。
// Run 模块只依赖外部模块的最小方法集合，便于单元测试用 mock keeper 替换。
type AuthKeeper interface {
	AddressCodec() address.Codec
	GetAccount(context.Context, sdk.AccAddress) sdk.AccountI // 仅用于模拟测试。
	// 从 account 模块引入的方法应在这里声明。
}

// RegistryKeeper 定义 x/run 读取 Agent / Workflow 定价和状态所需的最小接口。
// 创建 Run 时要读取目标状态和价格，因此这里保持只读查询能力，不暴露 registry 写接口。
type RegistryKeeper interface {
	GetAgent(context.Context, uint64) (registrytypes.Agent, error)
	GetWorkflow(context.Context, uint64) (registrytypes.Workflow, error)
}

// BankKeeper 定义 x/run 查询用户可用余额和原子扣费直接付款所需的最小银行接口。
// 创建授权和 Run 都不移动资金；每笔确认消费直接从 Run.creator 转给 Run.payee。
type BankKeeper interface {
	SpendableCoins(context.Context, sdk.AccAddress) sdk.Coins

	// SendCoins 的收付款地址都来自已落链的 Run 快照。
	// Operator 只能上报用量，不能替换地址，也不能把资金先转入 Run 模块地址。
	SendCoins(context.Context, sdk.AccAddress, sdk.AccAddress, sdk.Coins) error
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
