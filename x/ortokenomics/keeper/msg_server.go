package keeper

import "orchain/x/ortokenomics/types"

type msgServer struct{ Keeper }

// NewMsgServerImpl 返回 Admin 与 Validator Owner 交易服务。
// 具体类型会在 Scheduled Exit 方法完成后统一断言完整的 protobuf MsgServer 接口。
func NewMsgServerImpl(k Keeper) *msgServer { return &msgServer{Keeper: k} }

var _ types.MsgServer = (*msgServer)(nil)
