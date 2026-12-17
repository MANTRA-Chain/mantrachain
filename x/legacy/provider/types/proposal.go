package types

import "github.com/cosmos/gogoproto/proto"

// String implements proto.Message; the proto turns the generated one off.
func (m *ConsumerAdditionProposal) String() string { return proto.CompactTextString(m) }
