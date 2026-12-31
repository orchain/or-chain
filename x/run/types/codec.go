package types

import (
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
)

func RegisterInterfaces(registrar codectypes.InterfaceRegistry) {
	registrar.RegisterImplementations((*sdk.Msg)(nil),
		&MsgCreateAgentRun{},
		&MsgCreateAgentRunFor{},
		&MsgCreateWorkflowRun{},
		&MsgCreateRunAuthorization{},
		&MsgUpdateRunAuthorization{},
		&MsgSetPlatformRunCreation{},
		&MsgRevokeRunAuthorization{},
		&MsgUpdateRunStatus{},
		&MsgRecordRunUsage{},
		&MsgCompleteRunResult{},
		&MsgUpdateParams{},
	)
	msgservice.RegisterMsgServiceDesc(registrar, &_Msg_serviceDesc)
}
