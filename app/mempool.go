package app

import (
	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"

	evmmempool "github.com/cosmos/evm/mempool"
	evmconfig "github.com/cosmos/evm/server"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// DefaultCosmosPoolMaxTxs is how many txs the EVM mempool's Cosmos pool holds
// when app.toml sets no positive mempool.max-txs. It is the size CometBFT's
// flood mempool had before the app-side mempool replaced it.
const DefaultCosmosPoolMaxTxs = 5000

// cosmosPoolMaxTxs returns the size limit of the EVM mempool's Cosmos pool,
// or a negative number when the EVM mempool is disabled.
//
// The sdk reads a mempool.max-txs of 0 as no limit, and 0 is what cosmos/evm's
// start command makes of the -1 in every app.toml written before v8.11.0.
// CometBFT holds no txs of its own in app mode, so nothing else would bound
// the pool; 0 gets the default instead.
func cosmosPoolMaxTxs(appOpts servertypes.AppOptions, logger log.Logger) int {
	maxTxs := evmconfig.GetCosmosPoolMaxTx(appOpts, logger)
	if maxTxs == 0 {
		logger.Info("mempool.max-txs is 0, using the default Cosmos pool size", "max-txs", DefaultCosmosPoolMaxTxs)
		return DefaultCosmosPoolMaxTxs
	}
	return maxTxs
}

func (app *App) configureEVMMempool(
	appOpts servertypes.AppOptions,
	logger log.Logger,
) (sdk.PrepareProposalHandler, sdk.ProcessProposalHandler) {
	cosmosPoolMaxTx := cosmosPoolMaxTxs(appOpts, logger)
	if cosmosPoolMaxTx < 0 || evmtypes.GetChainConfig() == nil {
		// default to nop mempool
		mpool := sdkmempool.NoOpMempool{}
		app.SetMempool(mpool)

		handler := baseapp.NewDefaultProposalHandler(mpool, app)
		return handler.PrepareProposalHandler(), handler.ProcessProposalHandler()
	}

	mpConfig := evmconfig.ResolveMempoolConfig(app.AnteHandler(), appOpts, logger)
	// as evmd does: a tx CometBFT admits but can never reap blocks its reap list
	if err := evmconfig.ValidateReapBounds(appOpts, mpConfig.BlockGasLimit); err != nil {
		panic(err)
	}
	txEncoder := evmmempool.NewTxEncoder(app.txConfig)
	evmRechecker := evmmempool.NewTxRechecker(mpConfig.AnteHandler, txEncoder)
	cosmosRechecker := evmmempool.NewTxRechecker(mpConfig.AnteHandler, txEncoder)

	evmMempool := evmmempool.NewMempool(
		app.CreateQueryContext,
		logger,
		app.EVMKeeper,
		app.FeeMarketKeeper,
		app.txConfig,
		evmRechecker,
		cosmosRechecker,
		mpConfig,
		cosmosPoolMaxTx,
	)
	app.EVMMempool = evmMempool
	app.SetMempool(evmMempool)

	checkTxTimeout := evmconfig.GetMempoolCheckTxTimeout(appOpts, logger)
	app.SetCheckTxHandler(evmMempool.NewCheckTxHandler(app.TxDecode, checkTxTimeout))
	app.SetInsertTxHandler(evmMempool.NewInsertTxHandler(app.TxDecode))
	app.SetReapTxsHandler(evmMempool.NewReapTxsHandler())
	// also follow blocks from Commit: CometBFT cancels the mempool's block
	// header subscription when it lags, e.g. during block sync
	app.SetPrepareCheckStater(func(ctx sdk.Context) {
		evmMempool.NotifyNewBlockAt(ctx.BlockHeight())
	})

	abciProposalHandler := baseapp.NewDefaultProposalHandler(evmMempool, app)
	abciProposalHandler.SetSignerExtractionAdapter(evmmempool.NewEthSignerExtractionAdapter(sdkmempool.NewDefaultSignerExtractionAdapter()))
	abciProposalHandler.SetTxSelector(&execTxSelector{
		app:    app,
		logger: logger.With("module", "proposal-exec"),
	})

	return abciProposalHandler.PrepareProposalHandler(), abciProposalHandler.ProcessProposalHandler()
}
