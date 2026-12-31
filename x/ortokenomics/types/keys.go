package types

import "cosmossdk.io/collections"

const (
	// ModuleName 同时作为模块账户名、状态命名空间和依赖注入名称。
	ModuleName = "ortokenomics"
	StoreKey   = ModuleName
)

var (
	ParamsKey             = collections.NewPrefix("params")
	AdminKey              = collections.NewPrefix("admin")
	PendingAdminKey       = collections.NewPrefix("pending_admin")
	RewardStateKey        = collections.NewPrefix("reward_state")
	ScheduledExitsKey     = collections.NewPrefix("scheduled_exits")
	ScheduledExitQueueKey = collections.NewPrefix("scheduled_exit_queue")
)
