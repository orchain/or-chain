package types

// DONTCOVER：该文件仅定义模块哨兵错误，不单独统计覆盖率。

import (
	"cosmossdk.io/errors"
)

// x/resource 模块哨兵错误。
var (
	ErrInvalidSigner        = errors.Register(ModuleName, 1100, "expected gov account as only signer for proposal message")
	ErrInvalidRequest       = errors.Register(ModuleName, 1101, "invalid resource request")
	ErrResourceNotFound     = errors.Register(ModuleName, 1102, "resource not found")
	ErrLeaseNotFound        = errors.Register(ModuleName, 1103, "lease not found")
	ErrUnauthorized         = errors.Register(ModuleName, 1104, "unauthorized resource operation")
	ErrInvalidState         = errors.Register(ModuleName, 1105, "invalid resource state transition")
	ErrOverflow             = errors.Register(ModuleName, 1106, "resource arithmetic overflow")
	ErrInsufficientBalance  = errors.Register(ModuleName, 1107, "insufficient resource payment balance")
	ErrInternal             = errors.Register(ModuleName, 1108, "internal resource module error")
	ErrInvalidAmount        = errors.Register(ModuleName, 1109, "invalid resource uor amount")
	ErrInvalidBillingPeriod = errors.Register(ModuleName, 1110, "invalid resource billing period")
	// 错误码 1111 曾用于已删除的分期领取入口，永久留空，避免旧客户端把新错误误解为 Claim 冲突。
	ErrEscrowUnderfunded  = errors.Register(ModuleName, 1112, "resource escrow balance is below liability")
	ErrInvalidTermination = errors.Register(ModuleName, 1113, "invalid resource lease termination reason")
)
