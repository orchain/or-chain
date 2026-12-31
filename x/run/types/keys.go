package types

import "cosmossdk.io/collections"

const (
	// ModuleName 定义模块名称。
	ModuleName = "run"

	// StoreKey 定义模块主 store key。
	StoreKey = ModuleName

	// GovModuleName 复制 gov 模块名，用于避免直接依赖 x/gov。
	// 如果上游 gov 模块名发生变化，这里也应同步更新。
	// 参考：https://github.com/cosmos/cosmos-sdk/blob/v0.52.0-beta.2/x/gov/types/keys.go#L9
	GovModuleName = "gov"
)

// ParamsKey 是读取 Params 的状态前缀。
var ParamsKey = collections.NewPrefix("p_run")

// RunsKey 是 Run 主表前缀，key 为 run_id。
var RunsKey = collections.NewPrefix("runs")

// NextRunIDKey 保存下一条 Run 自增 ID。
var NextRunIDKey = collections.NewPrefix("next_run_id")

// RunAuthorizationsKey 是授权历史主表前缀，key 为不可复用的 authorization_id。
var RunAuthorizationsKey = collections.NewPrefix("run_authorizations")

// CurrentAuthorizationByOwnerKey 保存规范 owner 地址到当前 authorization_id 的唯一指针。
var CurrentAuthorizationByOwnerKey = collections.NewPrefix("current_authorization_by_owner")

// NextAuthorizationIDKey 保存下一条全局 Run 授权自增 ID。
var NextAuthorizationIDKey = collections.NewPrefix("next_authorization_id")

// RunUsageChargesKey 保存 (run_id, usage_sequence) 唯一消费流水。
var RunUsageChargesKey = collections.NewPrefix("run_usage_charges")

// AuthorizationChargeIndexKey 保存 (authorization_id, (run_id, usage_sequence)) 二级定位键。
var AuthorizationChargeIndexKey = collections.NewPrefix("authorization_charge_index")

// RunExpiryQueueKey 保存按 (expires_at, run_id) 排序的待过期 Run 二级索引。
var RunExpiryQueueKey = collections.NewPrefix("run_expiry_queue")

// RunExpiryCursorAtKey 与 RunExpiryCursorIDKey 共同保存有界过期扫描的最后候选位置。
var RunExpiryCursorAtKey = collections.NewPrefix("run_expiry_cursor_at")

var RunExpiryCursorIDKey = collections.NewPrefix("run_expiry_cursor_id")
