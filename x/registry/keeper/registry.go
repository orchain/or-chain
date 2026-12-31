package keeper

import (
	"context"
	"errors"
	"fmt"
	"math"

	"cosmossdk.io/collections"
	"github.com/cosmos/cosmos-sdk/types/query"

	"orchain/x/registry/types"
)

// GetAgent 按主键读取 Agent，调用方用于详情查询、运行前校验和测试断言。
func (k Keeper) GetAgent(ctx context.Context, agentID uint64) (types.Agent, error) {
	agent, err := k.Agents.Get(ctx, agentID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.Agent{}, types.ErrAgentNotFound.Wrapf("agent_id %d", agentID)
	}
	if err != nil {
		// 只有真正缺失的 key 才能转成业务 not found；解码失败代表状态损坏，必须向上暴露。
		return types.Agent{}, err
	}
	if agent.AgentId != agentID {
		// Agents 表 key 和 value.AgentId 都会被更新/查询路径使用；
		// 不一致会导致读取 key=1 后写回 key=2，必须阻止主键漂移。
		return types.Agent{}, types.ErrInternal.Wrapf("agent_id mismatch: key %d value %d", agentID, agent.AgentId)
	}
	return agent, nil
}

// SetAgent 保存 Agent 主记录。
func (k Keeper) SetAgent(ctx context.Context, agent types.Agent) error {
	// Registry 当前只维护主表，owner 过滤在查询分页时完成；后续如需高性能 owner 查询再补二级索引。
	return k.Agents.Set(ctx, agent.AgentId, agent)
}

// GetWorkflow 按主键读取 Workflow，调用方用于详情查询、运行前校验和测试断言。
func (k Keeper) GetWorkflow(ctx context.Context, workflowID uint64) (types.Workflow, error) {
	workflow, err := k.Workflows.Get(ctx, workflowID)
	if errors.Is(err, collections.ErrNotFound) {
		return types.Workflow{}, types.ErrWorkflowNotFound.Wrapf("workflow_id %d", workflowID)
	}
	if err != nil {
		// Workflow 主表如果存在坏字节，不能伪装成不存在，否则会掩盖迁移或存储损坏。
		return types.Workflow{}, err
	}
	if workflow.WorkflowId != workflowID {
		// Workflow 主键漂移会让 UpdateWorkflow 把记录写到另一个 key；
		// 发现 key/value 不一致时必须按 Registry 内部状态错误返回。
		return types.Workflow{}, types.ErrInternal.Wrapf("workflow_id mismatch: key %d value %d", workflowID, workflow.WorkflowId)
	}
	return workflow, nil
}

// SetWorkflow 保存 Workflow 主记录。
func (k Keeper) SetWorkflow(ctx context.Context, workflow types.Workflow) error {
	// Workflow 与 Agent 分表保存，避免两类业务对象共用状态字段后出现兼容负担。
	return k.Workflows.Set(ctx, workflow.WorkflowId, workflow)
}

// nextAgentID 读取并递增 Agent 自增 ID，未初始化时从 1 开始。
func (k Keeper) nextAgentID(ctx context.Context) (uint64, error) {
	id, err := k.nextAgentIDCandidate(ctx)
	if err != nil {
		return 0, err
	}
	if err := k.NextAgentID.Set(ctx, id+1); err != nil {
		return 0, err
	}
	return id, nil
}

func (k Keeper) nextAgentIDCandidate(ctx context.Context) (uint64, error) {
	id, err := k.NextAgentID.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		// 允许重置链后，next_agent_id 是 Genesis 必需状态；
		// 用户注册交易不得为兼容旧状态 Walk 全部 Agents，否则发号成本会随历史数据线性增长。
		return 0, types.ErrInternal.Wrap("next_agent_id is not initialized")
	}
	if err != nil {
		// next_agent_id 解码失败代表发号状态损坏，不能按未初始化从 1 重新发号。
		return 0, err
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_agent_id must be positive")
	}
	if id == math.MaxUint64 {
		// Agent 自增主键不能回绕到 0，否则后续查询和 genesis 校验都会把状态视为损坏。
		return 0, types.ErrOverflow.Wrap("next_agent_id overflow")
	}
	occupied, err := k.Agents.Has(ctx, id)
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to check next_agent_id %d: %v", id, err)
	}
	if occupied {
		// 候选主键已存在表示发号状态异常；只检查该精确键即可阻止覆盖，
		// 无需为了防御坏状态让每次正常注册都扫描全部历史 Agent。
		return 0, types.ErrInternal.Wrapf("next_agent_id %d already exists", id)
	}
	return id, nil
}

// nextWorkflowID 读取并递增 Workflow 自增 ID，未初始化时从 1 开始。
func (k Keeper) nextWorkflowID(ctx context.Context) (uint64, error) {
	id, err := k.nextWorkflowIDCandidate(ctx)
	if err != nil {
		return 0, err
	}
	if err := k.NextWorkflowID.Set(ctx, id+1); err != nil {
		return 0, err
	}
	return id, nil
}

func (k Keeper) nextWorkflowIDCandidate(ctx context.Context) (uint64, error) {
	id, err := k.NextWorkflowID.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		// Workflow 发号序列由 Genesis 强制初始化；缺失代表状态不完整，
		// 不能在普通注册交易中扫描 Workflows 主表猜测下一个编号。
		return 0, types.ErrInternal.Wrap("next_workflow_id is not initialized")
	}
	if err != nil {
		// next_workflow_id 坏值必须阻止注册，避免 workflow 主键序列倒退。
		return 0, err
	}
	if id == 0 {
		return 0, types.ErrInternal.Wrap("next_workflow_id must be positive")
	}
	if id == math.MaxUint64 {
		// Workflow 自增主键到达 uint64 上限时直接拒绝，避免 next_workflow_id 写成 0。
		return 0, types.ErrOverflow.Wrap("next_workflow_id overflow")
	}
	occupied, err := k.Workflows.Has(ctx, id)
	if err != nil {
		return 0, types.ErrInternal.Wrapf("failed to check next_workflow_id %d: %v", id, err)
	}
	if occupied {
		// 精确主键占用检查保护历史 Workflow 和 Run.target_id 解释，
		// 同时让正常发号保持固定次数的 KV 操作。
		return 0, types.ErrInternal.Wrapf("next_workflow_id %d already exists", id)
	}
	return id, nil
}

// paginateAgents 复用 SDK collection pagination，按需追加 owner 过滤。
func (k Keeper) paginateAgents(ctx context.Context, pageReq *query.PageRequest, owner string) ([]types.Agent, *query.PageResponse, error) {
	params, err := k.loadParams(ctx)
	if err != nil {
		return nil, nil, err
	}
	// owner 过滤发生在遍历阶段，适合当前演示规模；如果数据量变大，应改为 collections 索引。
	predicate := func(id uint64, agent types.Agent) (bool, error) {
		if agent.AgentId != id {
			// 分页遍历不能绕过详情 Getter 的主键一致性检查，否则目录列表会输出不可回读的 Agent。
			return false, types.ErrInternal.Wrapf("agent_id mismatch: key %d value %d", id, agent.AgentId)
		}
		if err := validateStoredAgentForRead(k.addressCodec, params, agent); err != nil {
			return false, err
		}
		if owner != "" {
			// 旧状态可能保存合法的大写 Bech32；owner 过滤必须按同一底层账户比较，不能按原始字符串大小写分裂目录。
			return storedAddressEquals(k.addressCodec, "agent owner", agent.Owner, owner)
		}
		return true, nil
	}
	if owner != "" && pageReq != nil && pageReq.Offset > 0 {
		// SDK v0.53 的 CollectionFilteredPaginate 会先按全表跳 offset、再执行 predicate；
		// owner 查询因此会重复/漏掉记录并把 total 加上不属于该 owner 的原始 offset，改走先过滤后分页的实现。
		return filteredRegistryOffsetPaginate(ctx, k.Agents, pageReq, predicate)
	}

	return query.CollectionFilteredPaginate(
		ctx,
		k.Agents,
		pageReq,
		predicate,
		func(_ uint64, agent types.Agent) (types.Agent, error) {
			return agent, nil
		},
	)
}

// paginateWorkflows 复用 SDK collection pagination，按需追加 owner 过滤。
func (k Keeper) paginateWorkflows(ctx context.Context, pageReq *query.PageRequest, owner string) ([]types.Workflow, *query.PageResponse, error) {
	params, err := k.loadParams(ctx)
	if err != nil {
		return nil, nil, err
	}
	// 与 Agent 查询保持同样语义，便于前端复用分页参数和 owner 过滤逻辑。
	predicate := func(id uint64, workflow types.Workflow) (bool, error) {
		if workflow.WorkflowId != id {
			// Workflow 列表同样要拒绝主键漂移，避免分页结果和详情/更新入口解释不一致。
			return false, types.ErrInternal.Wrapf("workflow_id mismatch: key %d value %d", id, workflow.WorkflowId)
		}
		if err := validateStoredWorkflowForRead(k.addressCodec, params, workflow); err != nil {
			return false, err
		}
		if owner != "" {
			// Workflow owner 查询与 Agent 使用同一地址 bytes 语义，兼容旧 genesis 的大小写别名。
			return storedAddressEquals(k.addressCodec, "workflow owner", workflow.Owner, owner)
		}
		return true, nil
	}
	if owner != "" && pageReq != nil && pageReq.Offset > 0 {
		return filteredRegistryOffsetPaginate(ctx, k.Workflows, pageReq, predicate)
	}

	return query.CollectionFilteredPaginate(
		ctx,
		k.Workflows,
		pageReq,
		predicate,
		func(_ uint64, workflow types.Workflow) (types.Workflow, error) {
			return workflow, nil
		},
	)
}

// filteredRegistryOffsetPaginate 为 owner 过滤修正 SDK collection offset 语义：offset 只跳过 predicate 命中的记录。
// key 分页和无过滤分页继续使用 SDK 实现；这里只覆盖其已确认错误的“过滤 + offset”组合，减少自定义分页面。
func filteredRegistryOffsetPaginate[V any](
	ctx context.Context,
	records collections.Map[uint64, V],
	pageReq *query.PageRequest,
	predicate func(uint64, V) (bool, error),
) ([]V, *query.PageResponse, error) {
	request := *pageReq
	if request.Offset > 0 && len(request.Key) != 0 {
		return nil, nil, fmt.Errorf("invalid request, either offset or key is expected, got both")
	}
	if request.Limit == 0 {
		// 保持 Cosmos SDK 默认分页契约：未传 limit 时使用 100，并自动计算 total。
		request.Limit = query.DefaultLimit
		request.CountTotal = true
	}

	var ranger collections.Ranger[uint64]
	if request.Reverse {
		ranger = (&collections.Range[uint64]{}).Descending()
	}
	iterator, err := records.Iterate(ctx, ranger)
	if err != nil {
		return nil, nil, err
	}
	defer iterator.Close()

	// 客户端 limit 是 uint64，不能直接作为 slice capacity 预分配；恶意超大 limit 不应在查询开始时触发内存分配 panic。
	var results []V
	response := &query.PageResponse{}
	var matched uint64
	var skipped uint64
	for ; iterator.Valid(); iterator.Next() {
		entry, err := iterator.KeyValue()
		if err != nil {
			return nil, nil, err
		}
		include, err := predicate(entry.Key, entry.Value)
		if err != nil {
			return nil, nil, err
		}
		if !include {
			continue
		}

		matched++
		if skipped < request.Offset {
			skipped++
			continue
		}
		if uint64(len(results)) < request.Limit {
			results = append(results, entry.Value)
			continue
		}
		if len(response.NextKey) == 0 {
			// next_key 指向本页之后第一条匹配记录；SDK key 分页会从该 key（含）继续，因此不会重复当前页末项。
			response.NextKey, err = encodeRegistryPageKey(records, entry.Key)
			if err != nil {
				return nil, nil, err
			}
		}
		if !request.CountTotal {
			return results, response, nil
		}
	}

	if request.CountTotal {
		// total 是 owner predicate 的完整命中数，绝不能把未命中的全表 offset 混入统计。
		response.Total = matched
	}
	return results, response, nil
}

// encodeRegistryPageKey 使用 collection 自身 KeyCodec 生成与 SDK key 分页完全兼容的续页主键。
func encodeRegistryPageKey[V any](records collections.Map[uint64, V], id uint64) ([]byte, error) {
	key := make([]byte, records.KeyCodec().Size(id))
	_, err := records.KeyCodec().Encode(key, id)
	return key, err
}
