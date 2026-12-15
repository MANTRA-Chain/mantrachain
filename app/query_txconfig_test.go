package app

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/stretchr/testify/require"
)

// connectVEBlock is a real mainnet block from the Connect oracle era: index 0
// is the oracle vote-extension pseudo-tx, index 1 a regular (failed) user tx.
type connectVEBlock struct {
	ChainID string    `json:"chain_id"`
	Height  int64     `json:"height"`
	Time    time.Time `json:"time"`
	Txs     []struct {
		Hash      string `json:"hash"`
		Index     uint32 `json:"index"`
		Tx        string `json:"tx"`
		Code      uint32 `json:"code"`
		Codespace string `json:"codespace"`
		Log       string `json:"log"`
	} `json:"txs"`
}

func loadConnectVEBlock(t *testing.T) (connectVEBlock, [][]byte) {
	t.Helper()
	bz, err := os.ReadFile("testdata/connect_ve_block_3103119.json")
	require.NoError(t, err)
	var blk connectVEBlock
	require.NoError(t, json.Unmarshal(bz, &blk))
	require.Len(t, blk.Txs, 2)

	raw := make([][]byte, len(blk.Txs))
	for i, tx := range blk.Txs {
		raw[i], err = base64.StdEncoding.DecodeString(tx.Tx)
		require.NoError(t, err)
	}
	return blk, raw
}

// mockCometRPC serves TxSearch, Tx and Block for a single block; every other
// CometRPC method panics through the nil embedded interface.
type mockCometRPC struct {
	client.CometRPC
	block   *coretypes.ResultBlock
	results []*coretypes.ResultTx
}

func newMockCometRPC(t *testing.T, blk connectVEBlock, raw [][]byte) *mockCometRPC {
	t.Helper()
	m := &mockCometRPC{
		block: &coretypes.ResultBlock{Block: &cmttypes.Block{
			Header: cmttypes.Header{ChainID: blk.ChainID, Height: blk.Height, Time: blk.Time},
			Data:   cmttypes.Data{Txs: make(cmttypes.Txs, len(raw))},
		}},
	}
	for i, tx := range blk.Txs {
		hash, err := hex.DecodeString(tx.Hash)
		require.NoError(t, err)
		m.block.Block.Data.Txs[i] = raw[i]
		m.results = append(m.results, &coretypes.ResultTx{
			Hash:     hash,
			Height:   blk.Height,
			Index:    tx.Index,
			Tx:       raw[i],
			TxResult: abci.ExecTxResult{Code: tx.Code, Codespace: tx.Codespace, Log: tx.Log},
		})
	}
	return m
}

func (m *mockCometRPC) TxSearch(_ context.Context, _ string, _ bool, _, _ *int, _ string) (*coretypes.ResultTxSearch, error) {
	return &coretypes.ResultTxSearch{Txs: m.results, TotalCount: len(m.results)}, nil
}

func (m *mockCometRPC) Tx(_ context.Context, hash []byte, _ bool) (*coretypes.ResultTx, error) {
	for _, r := range m.results {
		if string(r.Hash) == string(hash) {
			return r, nil
		}
	}
	return nil, os.ErrNotExist
}

func (m *mockCometRPC) Block(_ context.Context, _ *int64) (*coretypes.ResultBlock, error) {
	return m.block, nil
}

func requireConnectVEPlaceholder(t *testing.T, app *App, txAny *codectypes.Any) {
	t.Helper()
	require.NotNil(t, txAny)
	var tx txtypes.Tx
	require.NoError(t, app.AppCodec().Unmarshal(txAny.Value, &tx))
	require.Equal(t, ConnectVoteExtensionMemo, tx.GetBody().GetMemo())
	require.Empty(t, tx.GetBody().GetMessages())
}

func TestQueryTxConfig_Decoder(t *testing.T) {
	app := MakeTestApp(t)
	_, raw := loadConnectVEBlock(t)
	base := app.TxConfig()
	wrapped := NewQueryTxConfig(base)

	t.Run("connect vote extension pseudo-tx", func(t *testing.T) {
		_, err := base.TxDecoder()(raw[0])
		require.Error(t, err, "the app's own decoder must keep rejecting it")

		tx, err := wrapped.TxDecoder()(raw[0])
		require.NoError(t, err)
		memoTx, ok := tx.(sdk.TxWithMemo)
		require.True(t, ok)
		require.Equal(t, ConnectVoteExtensionMemo, memoTx.GetMemo())
		require.Empty(t, tx.GetMsgs())
		// x/auth/tx's mkTxResult requires AsAny
		_, ok = tx.(interface{ AsAny() *codectypes.Any })
		require.True(t, ok)
	})

	t.Run("regular tx decodes as before", func(t *testing.T) {
		want, err := base.TxDecoder()(raw[1])
		require.NoError(t, err)
		got, err := wrapped.TxDecoder()(raw[1])
		require.NoError(t, err)
		wantBz, err := base.TxEncoder()(want)
		require.NoError(t, err)
		gotBz, err := base.TxEncoder()(got)
		require.NoError(t, err)
		require.Equal(t, wantBz, gotBz)
		require.Equal(t, raw[1], gotBz)
	})

	t.Run("other undecodable bytes still fail", func(t *testing.T) {
		for _, bz := range [][]byte{[]byte("invalid"), {0x28, 0xb5, 0x2f}, {}} {
			_, err := base.TxDecoder()(bz)
			if err == nil {
				continue
			}
			_, err = wrapped.TxDecoder()(bz)
			require.Error(t, err, "bytes %x", bz)
		}
	})

	t.Run("undecodable bytes with the zstd magic get the placeholder", func(t *testing.T) {
		// the payload is not checked: the magic alone selects the placeholder
		bz := slices.Concat(connectVoteExtensionMagic, []byte("junk"))
		_, err := base.TxDecoder()(bz)
		require.Error(t, err)

		tx, err := wrapped.TxDecoder()(bz)
		require.NoError(t, err)
		memoTx, ok := tx.(sdk.TxWithMemo)
		require.True(t, ok)
		require.Equal(t, ConnectVoteExtensionMemo, memoTx.GetMemo())
		require.Empty(t, tx.GetMsgs())
	})

	t.Run("wrapping is idempotent", func(t *testing.T) {
		require.Equal(t, wrapped, NewQueryTxConfig(wrapped))
	})
}

func TestQueryTxConfig_QueryTxsByEvents(t *testing.T) {
	app := MakeTestApp(t)
	blk, raw := loadConnectVEBlock(t)
	clientCtx := client.Context{}.
		WithClient(newMockCometRPC(t, blk, raw)).
		WithCodec(app.AppCodec()).
		WithInterfaceRegistry(app.InterfaceRegistry()).
		WithTxConfig(NewQueryTxConfig(app.TxConfig()))

	res, err := authtx.QueryTxsByEvents(clientCtx, 1, 100, "tx.height = 3103119", "")
	require.NoError(t, err)
	require.EqualValues(t, 2, res.TotalCount)
	require.Len(t, res.Txs, 2, "the oracle pseudo-tx must not be dropped or fail the query")

	require.EqualValues(t, 2, res.Txs[0].Code)
	require.Equal(t, blk.Txs[0].Hash, res.Txs[0].TxHash)
	requireConnectVEPlaceholder(t, app, res.Txs[0].Tx)

	require.EqualValues(t, 5, res.Txs[1].Code)
	require.Equal(t, blk.Txs[1].Hash, res.Txs[1].TxHash)

	vote, err := authtx.QueryTx(clientCtx, blk.Txs[0].Hash)
	require.NoError(t, err)
	requireConnectVEPlaceholder(t, app, vote.Tx)
}

// TestRegisterTxService_ConnectVEBlock goes through the gRPC routes registered
// by App.RegisterTxService, with a client context that is not wrapped yet.
func TestRegisterTxService_ConnectVEBlock(t *testing.T) {
	app := MakeTestApp(t)
	blk, raw := loadConnectVEBlock(t)
	app.RegisterTxService(client.Context{}.
		WithClient(newMockCometRPC(t, blk, raw)).
		WithCodec(app.AppCodec()).
		WithInterfaceRegistry(app.InterfaceRegistry()).
		WithTxConfig(app.TxConfig()))
	// GetBlockWithTxs only serves heights up to the context's block height
	ctx := app.NewContext(true).WithBlockHeight(blk.Height)

	query := func(route string, req, resp interface {
		Marshal() ([]byte, error)
		Unmarshal([]byte) error
	},
	) {
		t.Helper()
		handler := app.GRPCQueryRouter().Route(route)
		require.NotNil(t, handler, route)
		data, err := req.Marshal()
		require.NoError(t, err)
		res, err := handler(ctx, &abci.RequestQuery{Path: route, Data: data})
		require.NoError(t, err)
		require.NoError(t, resp.Unmarshal(res.Value))
	}

	var events txtypes.GetTxsEventResponse
	query("/cosmos.tx.v1beta1.Service/GetTxsEvent",
		&txtypes.GetTxsEventRequest{Query: "tx.height = 3103119", Page: 1, Limit: 100}, &events)
	require.EqualValues(t, 2, events.Total)
	require.Len(t, events.TxResponses, 2)
	require.EqualValues(t, 2, events.TxResponses[0].Code)
	requireConnectVEPlaceholder(t, app, events.TxResponses[0].Tx)

	var block txtypes.GetBlockWithTxsResponse
	query("/cosmos.tx.v1beta1.Service/GetBlockWithTxs",
		&txtypes.GetBlockWithTxsRequest{Height: blk.Height}, &block)
	require.Len(t, block.Txs, 2)
	require.Equal(t, ConnectVoteExtensionMemo, block.Txs[0].GetBody().GetMemo())
}
