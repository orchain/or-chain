package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	gethtypes "github.com/ethereum/go-ethereum/core/types"

	"orchain/internal/platform"
	pc "orchain/precompiles/origins"
	tokenomicstypes "orchain/x/ortokenomics/types"
	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

// isDirectAdminMessage 处理 Admin 兼任 Operator 时的最小管理白名单。
// 消息必须由管理字段中的账户本人直签，身份每次读取当前交易上下文；
// 提名钱包仅能接受交接，不能在接受前调用任何其他管理消息。
func (app *App) isDirectAdminMessage(ctx sdk.Context, msg sdk.Msg, signer string) bool {
	if isNilSDKMessage(msg) {
		return false
	}
	var authority string
	switch typed := msg.(type) {
	case *evmtypes.MsgEthereumTx:
		// 双角色钱包仅可发送零金额的既定管理调用，禁止夹带代码授权或通过代理放宽执行器限制。
		tx := typed.AsTransaction()
		if tx == nil || tx.To() == nil || *tx.To() != pc.AdminAddress || tx.Value() == nil || tx.Value().Sign() != 0 {
			return false
		}
		switch tx.Type() {
		case gethtypes.LegacyTxType, gethtypes.AccessListTxType, gethtypes.DynamicFeeTxType:
		default:
			return false
		}
		// 以链上激活列表为准，防止尚未执行升级时将普通空地址误判为可用接口。
		params := app.EVMKeeper.GetParams(ctx)
		if !app.EVMKeeper.IsAvailableStaticPrecompile(&params, pc.AdminAddress) {
			return false
		}
		method := pc.AdminWriteMethod(tx.Data())
		if method == "" {
			return false
		}
		if method == "acceptAdmin" {
			pending, err := app.OrtokenomicsKeeper.PendingAdmin.Get(ctx)
			return err == nil && platform.IsConfiguredExecutorAddress(pending, signer)
		}
		return app.OrtokenomicsKeeper.RequireAdmin(ctx, signer) == nil
	case *registrytypes.MsgUpdateParams:
		authority = typed.Authority
	case *runtypes.MsgUpdateParams:
		authority = typed.Authority
	case *resourcetypes.MsgUpdateParams:
		authority = typed.Authority
	case *tokenomicstypes.MsgUpdateParams:
		authority = typed.Authority
	case *tokenomicstypes.MsgSetRewardPaused:
		authority = typed.Authority
	case *tokenomicstypes.MsgProposeAdmin:
		authority = typed.Authority
	case *tokenomicstypes.MsgUpdateSlashingParams:
		authority = typed.Authority
	case *tokenomicstypes.MsgScheduleUpgrade:
		authority = typed.Authority
	case *tokenomicstypes.MsgCancelUpgrade:
		authority = typed.Authority
	case *tokenomicstypes.MsgAcceptAdmin:
		// 接受方此时尚不是当前 Admin，单独比较链上候选身份；其他路径仍校验当前 Admin。
		pending, err := app.OrtokenomicsKeeper.PendingAdmin.Get(ctx)
		return err == nil && platform.IsConfiguredExecutorAddress(typed.PendingAdmin, signer) &&
			platform.IsConfiguredExecutorAddress(pending, signer)
	default:
		return false
	}
	return platform.IsConfiguredExecutorAddress(authority, signer) &&
		app.OrtokenomicsKeeper.RequireAdmin(ctx, signer) == nil
}
