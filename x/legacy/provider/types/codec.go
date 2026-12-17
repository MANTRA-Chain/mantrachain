package types

import (
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
)

// RegisterInterfaces registers the provider's messages, so that what holds
// them in state still decodes.
func RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	registry.RegisterImplementations(
		(*sdk.Msg)(nil),
		&MsgConsumerAddition{},
		&MsgConsumerRemoval{},
		&MsgConsumerModification{},
		&MsgAssignConsumerKey{},
		&MsgCreateConsumer{},
		&MsgUpdateConsumer{},
		&MsgRemoveConsumer{},
		&MsgChangeRewardDenoms{},
		&MsgUpdateParams{},
		&MsgSubmitConsumerMisbehaviour{},
		&MsgSubmitConsumerDoubleVoting{},
		&MsgOptIn{},
		&MsgOptOut{},
		&MsgSetConsumerCommissionRate{},
	)
	msgservice.RegisterMsgServiceDesc(registry, &_Msg_serviceDesc)
}
