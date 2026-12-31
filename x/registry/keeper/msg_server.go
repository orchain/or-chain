package keeper

import (
	"orchain/x/registry/types"
)

type msgServer struct {
	Keeper
}

// NewMsgServerImpl 基于传入 Keeper 创建 MsgServer 接口实现。
func NewMsgServerImpl(keeper Keeper) types.MsgServer {
	return &msgServer{Keeper: keeper}
}

var _ types.MsgServer = msgServer{}
