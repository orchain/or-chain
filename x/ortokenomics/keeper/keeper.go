package keeper

import (
	"context"

	"cosmossdk.io/collections"
	"cosmossdk.io/core/address"
	corestore "cosmossdk.io/core/store"
	"github.com/cosmos/cosmos-sdk/codec"

	"orchain/x/ortokenomics/types"
)

// Keeper 保存 OR Tokenomics 的共识状态及其最小外部依赖。
type Keeper struct {
	storeService  corestore.KVStoreService
	cdc           codec.Codec
	addressCodec  address.Codec
	bankKeeper    types.BankKeeper
	stakingKeeper types.StakingKeeper
	// distributionKeeper 将 Gas 奖励计入标准佣金和委托奖励，沿用原有领取入口。
	distributionKeeper types.DistributionKeeper
	slashingKeeper     types.SlashingKeeper
	upgradeKeeper      types.UpgradeKeeper

	Schema             collections.Schema
	Params             collections.Item[types.Params]
	Admin              collections.Item[string]
	PendingAdmin       collections.Item[string]
	RewardState        collections.Item[types.RewardState]
	ScheduledExits     collections.Map[string, types.ScheduledExit]
	ScheduledExitQueue collections.KeySet[collections.Pair[int64, string]]
}

// GetParams 为 Ante、EVM guard 和查询层提供只读参数入口。
func (k Keeper) GetParams(ctx context.Context) (types.Params, error) { return k.Params.Get(ctx) }

// NewKeeper 建立模块状态表；所有资金移动仍交给标准 x/bank 和 x/staking keeper。
func NewKeeper(
	storeService corestore.KVStoreService,
	cdc codec.Codec,
	addressCodec address.Codec,
	bankKeeper types.BankKeeper,
	stakingKeeper types.StakingKeeper,
	distributionKeeper types.DistributionKeeper,
	slashingKeeper types.SlashingKeeper,
	upgradeKeeper types.UpgradeKeeper,
) Keeper {
	if bankKeeper == nil || stakingKeeper == nil || distributionKeeper == nil || slashingKeeper == nil || upgradeKeeper == nil {
		panic("ortokenomics keepers cannot be nil")
	}
	sb := collections.NewSchemaBuilder(storeService)
	k := Keeper{
		storeService:       storeService,
		cdc:                cdc,
		addressCodec:       addressCodec,
		bankKeeper:         bankKeeper,
		stakingKeeper:      stakingKeeper,
		distributionKeeper: distributionKeeper,
		slashingKeeper:     slashingKeeper,
		upgradeKeeper:      upgradeKeeper,
		Params:             collections.NewItem(sb, types.ParamsKey, "params", codec.CollValue[types.Params](cdc)),
		Admin:              collections.NewItem(sb, types.AdminKey, "admin", collections.StringValue),
		PendingAdmin:       collections.NewItem(sb, types.PendingAdminKey, "pending_admin", collections.StringValue),
		RewardState:        collections.NewItem(sb, types.RewardStateKey, "reward_state", codec.CollValue[types.RewardState](cdc)),
		ScheduledExits: collections.NewMap(
			sb,
			types.ScheduledExitsKey,
			"scheduled_exits",
			collections.StringKey,
			codec.CollValue[types.ScheduledExit](cdc),
		),
		ScheduledExitQueue: collections.NewKeySet(
			sb,
			types.ScheduledExitQueueKey,
			"scheduled_exit_queue",
			collections.PairKeyCodec(collections.Int64Key, collections.StringKey),
		),
	}
	schema, err := sb.Build()
	if err != nil {
		panic(err)
	}
	k.Schema = schema
	return k
}
