package types

// DONTCOVER：该文件仅定义模块哨兵错误，不单独统计覆盖率。

import (
	"cosmossdk.io/errors"
)

// x/run 模块哨兵错误。
var (
	ErrInvalidSigner          = errors.Register(ModuleName, 1100, "expected gov account as only signer for proposal message")
	ErrInvalidRequest         = errors.Register(ModuleName, 1101, "invalid run request")
	ErrRunNotFound            = errors.Register(ModuleName, 1102, "run not found")
	ErrUnauthorized           = errors.Register(ModuleName, 1103, "unauthorized run operation")
	ErrInvalidState           = errors.Register(ModuleName, 1104, "invalid run state transition")
	ErrInsufficientBalance    = errors.Register(ModuleName, 1105, "insufficient uor balance")
	ErrOverflow               = errors.Register(ModuleName, 1106, "run arithmetic overflow")
	ErrInternal               = errors.Register(ModuleName, 1107, "internal run module error")
	ErrInvalidAmount          = errors.Register(ModuleName, 1108, "invalid uor amount")
	ErrAlreadySettled         = errors.Register(ModuleName, 1109, "run already completed")
	ErrAuthorizationNotFound  = errors.Register(ModuleName, 1110, "run authorization not found")
	ErrAuthorizationInactive  = errors.Register(ModuleName, 1111, "run authorization is not active")
	ErrAuthorizationConflict  = errors.Register(ModuleName, 1112, "current run authorization already exists")
	ErrUsageAlreadyRecorded   = errors.Register(ModuleName, 1113, "run usage sequence already recorded")
	ErrRunUsageChargeNotFound = errors.Register(ModuleName, 1114, "run usage charge not found")
)
