package keeper

import (
	"orchain/x/registry/types"
)

var _ types.QueryServer = queryServer{}

// NewQueryServerImpl 基于传入 Keeper 创建 QueryServer 接口实现。
func NewQueryServerImpl(k Keeper) types.QueryServer {
	return queryServer{k}
}

type queryServer struct {
	k Keeper
}
