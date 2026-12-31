package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// emitTokenomicsEvent 统一写入可索引事件，用于审计 Admin 和奖励状态变化。
func emitTokenomicsEvent(ctx context.Context, eventType string, attributes ...sdk.Attribute) {
	sdk.UnwrapSDKContext(ctx).EventManager().EmitEvent(sdk.NewEvent(eventType, attributes...))
}
