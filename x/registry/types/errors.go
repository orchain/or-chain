package types

// DONTCOVER：该文件仅定义模块哨兵错误，不单独统计覆盖率。

import (
	"cosmossdk.io/errors"
)

// x/registry 模块哨兵错误。
var (
	ErrInvalidSigner    = errors.Register(ModuleName, 1100, "expected gov account as only signer for proposal message")
	ErrInvalidRequest   = errors.Register(ModuleName, 1101, "invalid registry request")
	ErrAgentNotFound    = errors.Register(ModuleName, 1102, "agent not found")
	ErrWorkflowNotFound = errors.Register(ModuleName, 1103, "workflow not found")
	ErrUnauthorized     = errors.Register(ModuleName, 1104, "unauthorized registry operation")
	ErrOverflow         = errors.Register(ModuleName, 1105, "registry arithmetic overflow")
	ErrInternal         = errors.Register(ModuleName, 1106, "internal registry module error")
	ErrInvalidAmount    = errors.Register(ModuleName, 1107, "invalid registry uor amount")
)
