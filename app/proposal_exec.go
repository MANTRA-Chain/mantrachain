package app

import (
	"context"
	"fmt"
	"time"

	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/spf13/cast"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/baseapp"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// FlagProposalExecBudget is the app.toml key for the time a proposer may
	// spend executing txs per proposal. Zero or less turns execution off.
	FlagProposalExecBudget    = "mempool.proposal-exec-budget"
	DefaultProposalExecBudget = time.Second
)

func proposalExecBudget(appOpts servertypes.AppOptions) time.Duration {
	v := appOpts.Get(FlagProposalExecBudget)
	if v == nil {
		return DefaultProposalExecBudget
	}
	budget, err := cast.ToDurationE(v)
	if err != nil {
		panic(fmt.Errorf("invalid %s: %w", FlagProposalExecBudget, err))
	}
	return budget
}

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
type execTxSelector struct {
	app    *App
	logger log.Logger
	budget time.Duration

	totalTxBytes uint64
	totalTxGas   uint64
	selectedTxs  [][]byte

	// ctx is the proposal's block context over the state branch, made for
	// the first tx to execute. It stays zero if the txs cannot be executed.
	ctx   sdk.Context
	begun bool
	// txStore branches the state branch for one tx. A tx leaves it clean for
	// the next, unless it fails and leaves writes behind.
	txStore   storetypes.CacheMultiStore
	spent     time.Duration
	executed  int
	dropped   int
	outOfTime bool
}

var _ baseapp.TxSelector = (*execTxSelector)(nil)

func (ts *execTxSelector) SelectedTxs(_ context.Context) [][]byte {
	txs := make([][]byte, len(ts.selectedTxs))
	copy(txs, ts.selectedTxs)
	return txs
}

// Clear ends a proposal: the sdk calls it when PrepareProposal returns.
func (ts *execTxSelector) Clear() {
	if ts.dropped > 0 || ts.outOfTime {
		ts.logger.Info("left txs out of the proposal",
			"height", ts.ctx.BlockHeight(),
			"executed", ts.executed,
			"dropped", ts.dropped,
			"out_of_time", ts.outOfTime,
			"spent", ts.spent.String(),
		)
	}
	*ts = execTxSelector{app: ts.app, logger: ts.logger, budget: ts.budget}
}

func (ts *execTxSelector) SelectTxForProposal(goCtx context.Context, maxTxBytes, maxBlockGas uint64, memTx sdk.Tx, txBz []byte) bool {
	txSize := uint64(cmttypes.ComputeProtoSizeForTxs([]cmttypes.Tx{txBz}))

	var txGasLimit uint64
	if gasTx, ok := memTx.(baseapp.GasTx); ok {
		txGasLimit = gasTx.GetGas()
	}

	// only execute and add the transaction if we have enough capacity
	if txSize+ts.totalTxBytes <= maxTxBytes && (maxBlockGas == 0 || txGasLimit+ts.totalTxGas <= maxBlockGas) {
		// Out of time, the proposal is closed as it stands, even empty: a tx
		// that was not executed may not pay. The first tx always runs.
		if ts.spent > ts.budget {
			ts.outOfTime = true
			return true
		}

		start := time.Now()
		pays := ts.pays(sdk.UnwrapSDKContext(goCtx), memTx, txBz)
		ts.spent += time.Since(start)
		if pays {
			if maxBlockGas > 0 {
				ts.totalTxGas += txGasLimit
			}
			ts.totalTxBytes += txSize
			ts.selectedTxs = append(ts.selectedTxs, txBz)
		}
	}

	// check if we've reached capacity; if so, we cannot select any more transactions
	return ts.totalTxBytes >= maxTxBytes || (maxBlockGas > 0 && ts.totalTxGas >= maxBlockGas)
}

// pays executes tx on top of the txs selected so far and reports whether its
// ante handler passed, which is when it pays in the block. As in FinalizeBlock,
// what its messages do is kept only if they all succeed.
func (ts *execTxSelector) pays(ctx sdk.Context, tx sdk.Tx, txBz []byte) bool {
	if !ts.begun {
		ts.begun = true
		ts.ctx = ts.branch(ctx)
	}
	if ts.ctx.IsZero() {
		return true
	}
	ts.executed++

	if ts.txStore == nil {
		ts.txStore = ts.ctx.MultiStore().CacheMultiStore()
	}
	// The sdk has just verified the signatures; the sequences are still
	// checked.
	txCtx := ts.ctx.
		WithMultiStore(ts.txStore).
		WithTxBytes(txBz).
		WithGasMeter(storetypes.NewInfiniteGasMeter()).
		WithEventManager(sdk.NewEventManager()).
		WithIsSigverifyTx(false)

	err := try(func() error {
		newCtx, err := ts.app.AnteHandler()(txCtx, tx, false)
		if !newCtx.IsZero() {
			// keep what the ante handler set up, such as the tx gas meter
			txCtx = newCtx.WithMultiStore(ts.txStore)
		}
		return err
	})
	if err != nil {
		ts.dropped++
		ts.txStore = nil
		ts.logger.Debug("left out tx that would not pay its fee", "err", err)
		return false
	}
	ts.txStore.Write()

	// Not in simulation mode: wasmd would then not store uploaded code, and a
	// message that uses it would fail here but not in the block.
	err = try(func() error {
		for _, msg := range tx.GetMsgs() {
			if _, err := ts.app.MsgServiceRouter().Handler(msg)(txCtx, msg); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		ts.txStore.Write()
	} else {
		ts.txStore = nil
	}

	// FinalizeBlock charges the block gas meter after every tx, and wasmd
	// tells the txs of a block apart by it.
	blockGas := ts.ctx.BlockGasMeter()
	blockGas.ConsumeGas(min(txCtx.GasMeter().GasConsumedToLimit(), blockGas.GasRemaining()), "block gas meter")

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

	// Not the store in ctx: it holds the ante effects of the sdk's
	// verification, which would be applied twice.
	branch := ctx.
		WithMultiStore(ts.app.CommitMultiStore().CacheMultiStore()).
		WithBlockGasMeter(storetypes.NewGasMeter(ctx.BlockGasMeter().Limit()))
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
