package app

import (
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/server"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/stretchr/testify/require"
)

// TestCosmosPoolMaxTxs checks the Cosmos pool is never left without a size
// limit: 0, which the sdk reads as no limit, gets the default.
func TestCosmosPoolMaxTxs(t *testing.T) {
	for name, tc := range map[string]struct {
		opts simtestutil.AppOptionsMap
		want int
	}{
		"unset":    {simtestutil.AppOptionsMap{}, DefaultCosmosPoolMaxTxs},
		"zero":     {simtestutil.AppOptionsMap{server.FlagMempoolMaxTxs: 0}, DefaultCosmosPoolMaxTxs},
		"positive": {simtestutil.AppOptionsMap{server.FlagMempoolMaxTxs: 7}, 7},
		"disabled": {simtestutil.AppOptionsMap{server.FlagMempoolMaxTxs: -1}, -1},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, cosmosPoolMaxTxs(tc.opts, log.NewNopLogger()))
		})
	}
}

func TestEVMMempool_ProcessProposalRejectsInvalidTxBytes(t *testing.T) {
	require.NoError(t, evmtypes.SetChainConfig(nil))
	app := SetupWithEmptyStore(t)
	require.NotNil(t, app.EVMMempool)
	req := &abci.RequestProcessProposal{
		Height: app.LastBlockHeight() + 1,
		Time:   time.Now().UTC(),
		Txs:    [][]byte{[]byte("invalid")},
	}
	resp, err := app.ProcessProposal(req)
	require.NoError(t, err)
	require.Equal(t, abci.ResponseProcessProposal_REJECT, resp.Status)
}
