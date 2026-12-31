package types

import (
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
)

// RegisterInterfaces 让 SDK 可以把交易中的 Any 解码为本模块消息。
func RegisterInterfaces(registrar codectypes.InterfaceRegistry) {
	registrar.RegisterImplementations((*sdk.Msg)(nil),
		&MsgUpdateParams{},
		&MsgSetRewardPaused{},
		&MsgProposeAdmin{},
		&MsgAcceptAdmin{},
		&MsgScheduleExit{},
		&MsgCancelScheduledExit{},
		&MsgUpdateSlashingParams{},
		&MsgScheduleUpgrade{},
		&MsgCancelUpgrade{},
	)
	msgservice.RegisterMsgServiceDesc(registrar, &_Msg_serviceDesc)
}
