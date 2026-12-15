package app

import (
	"bytes"

	"github.com/cosmos/cosmos-sdk/client"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// connectVoteExtensionMagic is the zstd frame magic number. While the Connect
// (Skip) oracle was wired in, the proposer injected the zstd-compressed
// ExtendedCommitInfo as the first "tx" of every block. CometBFT indexed those
// pseudo-txs (result code 2, tx parse error), so any tx query that returns one
// fails to decode it.
//
// A real TxRaw always starts with 0x0a (field 1, length-delimited), so a tx can
// never carry this prefix.
var connectVoteExtensionMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// ConnectVoteExtensionMemo is the memo of the placeholder tx returned for a
// Connect vote-extension pseudo-tx.
const ConnectVoteExtensionMemo = "connect oracle vote extensions (injected by proposer, not a user tx)"

// queryTxConfig wraps a TxConfig for the client side only (tx gRPC/REST
// service and CLI). Its decoder returns an empty placeholder tx for Connect
// vote-extension pseudo-txs instead of failing, so that GetTx, GetTxsEvent,
// GetBlockWithTxs and the tx query CLI keep working on blocks from the oracle
// era. Every other input decodes exactly as with the wrapped TxConfig.
//
// It must never be used for consensus decoding (baseapp).
type queryTxConfig struct {
	client.TxConfig
}

// NewQueryTxConfig returns txConfig wrapped with a decoder that tolerates
// Connect vote-extension pseudo-txs. Wrapping an already wrapped TxConfig
// returns it unchanged.
func NewQueryTxConfig(txConfig client.TxConfig) client.TxConfig {
	if _, ok := txConfig.(queryTxConfig); ok {
		return txConfig
	}
	return queryTxConfig{TxConfig: txConfig}
}

// TxDecoder implements client.TxConfig.
func (c queryTxConfig) TxDecoder() sdk.TxDecoder {
	decode := c.TxConfig.TxDecoder()
	return func(txBytes []byte) (sdk.Tx, error) {
		tx, err := decode(txBytes)
		if err != nil && bytes.HasPrefix(txBytes, connectVoteExtensionMagic) {
			builder := c.NewTxBuilder()
			builder.SetMemo(ConnectVoteExtensionMemo)
			return builder.GetTx(), nil
		}
		return tx, err
	}
}
