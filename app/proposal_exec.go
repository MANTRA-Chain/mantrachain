package app

import (
	"context"
	"fmt"

	cmttypes "github.com/cometbft/cometbft/types"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// execTxSelector is the sdk's default tx selector, except that it executes a
// tx before adding it to the proposal and leaves out those that fail to pay
// their fee.
//
// CheckTx and the sdk's proposal verification run the ante handler on the last
// committed state, so they miss what BeginBlock and the messages of earlier txs
// do to it: a higher base fee, a balance moved away. Txs that can then not pay
// are admitted, take up block gas, and fail in FinalizeBlock without paying
// (cosmos/cosmos-sdk#4695).
//
// Execution happens on a branch of the committed state that is dropped with
// the proposal. The sdk has verified every tx it hands over and copes with one
// that is then not selected, so ProcessProposal needs no change.
//
// The block gas limit alone bounds what a proposal executes: timeout_propose
// has to leave a proposer the time to fill a block.
type execTxSelector struct {
	app    *App
	logger log.Logger

	totalTxBytes uint64
	totalTxGas   uint64
	selectedTxs  [][]byte

	// ctx is the proposal's block context over the state branch, made for
	// the first tx to execute. It stays zero if the txs cannot be executed.
	ctx      sdk.Context
	begun    bool
	executed int
	dropped  int
}

var _ baseapp.TxSelector = (*execTxSelector)(nil)

func (ts *execTxSelector) SelectedTxs(_ context.Context) [][]byte {
	txs := make([][]byte, len(ts.selectedTxs))
	copy(txs, ts.selectedTxs)
	return txs
}

// Clear ends a proposal: the sdk calls it when PrepareProposal returns.
func (ts *execTxSelector) Clear() {
	if ts.dropped > 0 {
		ts.logger.Info("left txs out of the proposal",
			"height", ts.ctx.BlockHeight(),
			"executed", ts.executed,
			"dropped", ts.dropped,
		)
	}
	*ts = execTxSelector{app: ts.app, logger: ts.logger}
}

func (ts *execTxSelector) SelectTxForProposal(goCtx context.Context, maxTxBytes, maxBlockGas uint64, memTx sdk.Tx, txBz []byte, gasWanted uint64) bool {
	txSize := uint64(cmttypes.ComputeProtoSizeForTxs([]cmttypes.Tx{txBz}))

	// only execute and add the transaction if we have enough capacity
	if txSize+ts.totalTxBytes > maxTxBytes {
		return ts.totalTxBytes >= maxTxBytes // skip this tx unless capacity is exhausted
	}

	var txGasLimit uint64
	if maxBlockGas > 0 {
		// count gas as the sdk's ProcessProposal does: the ante-reported
		// gasWanted, else the declared gas limit
		txGasLimit = gasWanted
		if txGasLimit == 0 {
			gasTx, ok := memTx.(baseapp.GasTx)
			if !ok {
				return false
			}
			txGasLimit = gasTx.GetGas()
		}

		if txGasLimit+ts.totalTxGas > maxBlockGas {
			return ts.totalTxGas >= maxBlockGas // skip this tx unless capacity is exhausted
		}
	}

	if !ts.begun {
		ts.begun = true
		ts.ctx = ts.branch(sdk.UnwrapSDKContext(goCtx))
	}
	if ts.ctx.IsZero() {
		return true // init failed, cannot execute any txs
	}

	if !ts.verifyTx(memTx, txBz) {
		return false
	}

	if maxBlockGas > 0 {
		ts.totalTxGas += txGasLimit
	}
	ts.totalTxBytes += txSize
	ts.selectedTxs = append(ts.selectedTxs, txBz)
	return false
}

// execPolicy is similar to how FinalizeBlock runs a tx, without changing mempool.
var execPolicy = baseapp.ExecModePolicy{
	SkipStatelessChecks: true, // the sdk's verification has just run them
	ExecuteMsgs:         true,
	EnforceBlockGas:     true,
	CommitMsgs:          true,
}

// verifyTx executes tx on top of the txs selected so far and reports whether its
// ante handler passed.
func (ts *execTxSelector) verifyTx(tx sdk.Tx, txBz []byte) bool {
	ts.executed++

	// The sdk has just verified the signatures; the sequences are still
	// checked.
	txCtx := ts.ctx.WithTxBytes(txBz)

	blockGas := ts.ctx.BlockGasMeter()
	charged := blockGas.GasConsumed()
	// The ante events are nil until the ante handler has passed.
	_, _, anteEvents, err := ts.app.RunTxWithContext(txCtx, execPolicy, false, tx)
	if err != nil && anteEvents == nil {
		// a tx that is left out takes none of the block's gas
		blockGas.RefundGas(blockGas.GasConsumed()-charged, "left out tx")
		ts.dropped++
		ts.logger.Debug("left out tx that would not pay its fee", "err", err)
		return false
	}
	return true
}

// branch returns ctx over a branch of the committed state on which BeginBlock
// has run, as FinalizeBlock has it for the first tx. The result is zero if the
// txs of this proposal cannot be executed.
func (ts *execTxSelector) branch(ctx sdk.Context) sdk.Context {
	// the genesis state is not in the store before the first commit
	if ts.app.LastBlockHeight() == 0 {
		return sdk.Context{}
	}
	// An upgrade due at this height migrates the state first. PreBlock does
	// that and nothing else to the state, so it is not run here.
	if plan, err := ts.app.UpgradeKeeper.GetUpgradePlan(ctx); err == nil && plan.ShouldExecute(ctx.HeaderInfo().Height) {
		return sdk.Context{}
	}

	// A fresh block gas meter, unless it is off as in FinalizeBlock: the sdk
	// turns it off by default, its no-op meter has no limit.
	blockGas := ctx.BlockGasMeter()
	if limit := blockGas.Limit(); limit > 0 {
		blockGas = storetypes.NewGasMeter(limit)
	}
	// Not the store in ctx: it holds the ante effects of the sdk's
	// verification, which would be applied twice.
	branch := ctx.
		WithMultiStore(ts.app.CommitMultiStore().CacheMultiStore()).
		WithBlockGasMeter(blockGas).
		WithGasMeter(storetypes.NewInfiniteGasMeter()).
		WithIsSigverifyTx(false)
	err := try(func() error {
		_, err := ts.app.BeginBlocker(branch.WithEventManager(sdk.NewEventManager()))
		return err
	})
	if err != nil {
		ts.logger.Error("begin block failed, not executing the proposal's txs", "err", err)
		return sdk.Context{}
	}
	return branch
}

// try runs fn and returns its error, or the panic it ended in. Running out of
// gas is one.
func try(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	return fn()
}
