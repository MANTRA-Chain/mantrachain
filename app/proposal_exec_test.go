package app

import (
	"encoding/json"
	"fmt"
	"math/big"
	"math/rand"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	wasmtestdata "github.com/CosmWasm/wasmd/x/wasm/keeper/testdata"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"

	utiltx "github.com/cosmos/evm/testutil/tx"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/ethereum/go-ethereum/common"
)

const (
	execTestChainID = "testing" // SetupWithEmptyStore's
	execTestMaxGas  = 100_000_000
	execTestFunds   = 1_000_000_000_000_000_000

	sendGas = 200_000
	// a spam tx and an honest one do not fit a block together
	spamGas   = 16_000_000
	honestGas = execTestMaxGas - spamGas
)

// execChain drives the app through ABCI, the way CometBFT does.
type execChain struct {
	t        *testing.T
	app      *App
	time     time.Time
	proposer []byte
}

// execTestChain outlives the test that starts it: x/vm sets process-wide
// config at genesis and refuses to do it twice.
var execTestChain *execChain

func newExecChain(t *testing.T) *execChain {
	t.Helper()
	if evmtypes.GetChainConfig() == nil {
		// without it the app runs on the no-op mempool
		require.NoError(t, evmtypes.SetChainConfig(nil))
	}
	app := SetupWithEmptyStore(t)
	require.NotNil(t, app.EVMMempool)
	genesis := GenesisStateWithSingleValidator(t, app)

	// what x/vm needs to run on the fee denom
	cdc := app.AppCodec()
	var bankState banktypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[banktypes.ModuleName], &bankState)
	bankState.DenomMetadata = []banktypes.Metadata{{
		Base:    FeeDenom,
		Display: "mantra",
		DenomUnits: []*banktypes.DenomUnit{
			{Denom: FeeDenom, Exponent: 0},
			{Denom: "mantra", Exponent: 18},
		},
	}}
	genesis[banktypes.ModuleName] = cdc.MustMarshalJSON(&bankState)

	var evmState evmtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[evmtypes.ModuleName], &evmState)
	evmState.Params.EvmDenom = FeeDenom
	evmState.Params.ExtendedDenomOptions = &evmtypes.ExtendedDenomOptions{ExtendedDenom: FeeDenom}
	genesis[evmtypes.ModuleName] = cdc.MustMarshalJSON(&evmState)

	// The base fee starts at its floor and rises after a block that declares
	// more than half the block gas limit.
	var feeMarketState feemarkettypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[feemarkettypes.ModuleName], &feeMarketState)
	feeMarketState.Params.NoBaseFee = false
	feeMarketState.Params.BaseFee = sdkmath.LegacyNewDec(1_000_000_000)
	feeMarketState.Params.MinGasPrice = feeMarketState.Params.BaseFee
	feeMarketState.Params.MinGasMultiplier = sdkmath.LegacyOneDec()
	genesis[feemarkettypes.ModuleName] = cdc.MustMarshalJSON(&feeMarketState)

	stateBytes, err := json.Marshal(genesis)
	require.NoError(t, err)
	require.EqualValues(t, execTestMaxGas, simtestutil.DefaultConsensusParams.Block.MaxGas)
	c := &execChain{t: t, app: app, time: time.Now().UTC()}
	_, err = app.InitChain(&abci.RequestInitChain{
		ChainId:         execTestChainID,
		Time:            c.time,
		ConsensusParams: simtestutil.DefaultConsensusParams,
		InitialHeight:   1,
		AppStateBytes:   stateBytes,
	})
	require.NoError(t, err)
	c.finalize()

	// x/vm looks the proposer up for the EVM's coinbase
	validators, err := app.StakingKeeper.GetAllValidators(c.committed())
	require.NoError(t, err)
	c.proposer, err = validators[0].GetConsAddr()
	require.NoError(t, err)
	return c
}

// finalize executes and commits txs as the next block, and returns their
// results.
func (c *execChain) finalize(txs ...[]byte) []*abci.ExecTxResult {
	c.t.Helper()
	c.time = c.time.Add(time.Second)
	res, err := c.app.FinalizeBlock(&abci.RequestFinalizeBlock{
		Height:          c.app.LastBlockHeight() + 1,
		Time:            c.time,
		Txs:             txs,
		ProposerAddress: c.proposer,
	})
	require.NoError(c.t, err)
	_, err = c.app.Commit()
	require.NoError(c.t, err)
	// CometBFT's event bus does this on a node
	c.app.EVMMempool.GetBlockchain().NotifyNewBlock()
	require.NoError(c.t, c.app.EVMMempool.GetTxPool().Sync())
	return res.TxResults
}

// propose returns the ids of the txs the node proposes for the next block.
func (c *execChain) propose() []string {
	c.t.Helper()
	// let the EVM pool promote what the last txs made executable
	require.NoError(c.t, c.app.EVMMempool.GetTxPool().Sync())
	res, err := c.app.PrepareProposal(&abci.RequestPrepareProposal{
		Height:          c.app.LastBlockHeight() + 1,
		Time:            c.time.Add(time.Second),
		MaxTxBytes:      1_000_000,
		ProposerAddress: c.proposer,
	})
	require.NoError(c.t, err)
	return ids(res.Txs...)
}

// accepted tells whether the other validators accept txs as the next block.
func (c *execChain) accepted(txs ...[]byte) bool {
	c.t.Helper()
	res, err := c.app.ProcessProposal(&abci.RequestProcessProposal{
		Height:          c.app.LastBlockHeight() + 1,
		Time:            c.time.Add(time.Second),
		Txs:             txs,
		ProposerAddress: c.proposer,
	})
	require.NoError(c.t, err)
	return res.Status == abci.ResponseProcessProposal_ACCEPT
}

// checkTx hands a tx to the node's mempool, as a client or a peer does.
func (c *execChain) checkTx(tx []byte) uint32 {
	c.t.Helper()
	res, err := c.app.CheckTx(&abci.RequestCheckTx{Tx: tx, Type: abci.CheckTxType_New})
	require.NoError(c.t, err)
	return res.Code
}

// committed is a context over the last committed state.
func (c *execChain) committed() sdk.Context {
	c.t.Helper()
	ctx, err := c.app.CreateQueryContext(0, false)
	require.NoError(c.t, err)
	return ctx
}

func (c *execChain) balance(addr sdk.AccAddress) sdkmath.Int {
	return c.app.BankKeeper.GetBalance(c.committed(), addr, FeeDenom).Amount
}

func (c *execChain) baseFee() int64 {
	return c.app.FeeMarketKeeper.GetBaseFee(c.committed()).Ceil().TruncateInt64()
}

// fund gives each account execTestFunds in the fee denom.
func (c *execChain) fund(addrs ...sdk.AccAddress) {
	c.t.Helper()
	ctx := c.app.NewUncachedContext(false, cmtproto.Header{})
	for _, addr := range addrs {
		initAccountWithCoins(c.app, ctx, addr, sdk.NewCoins(sdk.NewInt64Coin(FeeDenom, execTestFunds)))
	}
	c.finalize() // commits it
}

// tx signs msgs with the given sequence, gas limit and gas price.
func (c *execChain) tx(key cryptotypes.PrivKey, sequence, gas uint64, gasPrice int64, msgs ...sdk.Msg) []byte {
	c.t.Helper()
	from := sdk.AccAddress(key.PubKey().Address())
	tx, err := simtestutil.GenSignedMockTx(
		rand.New(rand.NewSource(1)),
		c.app.TxConfig(),
		msgs,
		sdk.NewCoins(sdk.NewCoin(FeeDenom, fee(gas, gasPrice))),
		gas,
		execTestChainID,
		[]uint64{c.app.AccountKeeper.GetAccount(c.committed(), from).GetAccountNumber()},
		[]uint64{sequence},
		key,
	)
	require.NoError(c.t, err)
	bz, err := c.app.TxConfig().TxEncoder()(tx)
	require.NoError(c.t, err)
	return bz
}

// evmTx signs an EVM transfer of value.
func (c *execChain) evmTx(key cryptotypes.PrivKey, nonce, gas uint64, gasPrice int64, to common.Address, value sdkmath.Int) []byte {
	c.t.Helper()
	msg := evmtypes.NewTx(&evmtypes.EvmTxArgs{
		ChainID:  evmtypes.GetEthChainConfig().ChainID,
		Nonce:    nonce,
		GasLimit: gas,
		GasPrice: big.NewInt(gasPrice),
		To:       &to,
		Amount:   value.BigInt(),
	})
	msg.From = key.PubKey().Address()
	tx, err := utiltx.PrepareEthTx(c.app.TxConfig(), key, msg)
	require.NoError(c.t, err)
	bz, err := c.app.TxConfig().TxEncoder()(tx)
	require.NoError(c.t, err)
	return bz
}

func send(from, to sdk.AccAddress, amount sdkmath.Int) sdk.Msg {
	return banktypes.NewMsgSend(from, to, sdk.NewCoins(sdk.NewCoin(FeeDenom, amount)))
}

func fee(gas uint64, gasPrice int64) sdkmath.Int {
	return sdkmath.NewIntFromUint64(gas).MulRaw(gasPrice)
}

// ids names txs by the start of their hash, which reads better than their
// bytes when a comparison fails.
func ids(txs ...[]byte) []string {
	names := make([]string, len(txs))
	for i, tx := range txs {
		names[i] = fmt.Sprintf("%X", cmttypes.Tx(tx).Hash()[:4])
	}
	return names
}

func failed(results []*abci.ExecTxResult) (n int) {
	for _, res := range results {
		if res.Code != 0 {
			n++
		}
	}
	return n
}

// TestProposalExec compares what the node proposes with what the other
// validators and the block itself make of the same txs.
func TestProposalExec(t *testing.T) {
	if execTestChain == nil {
		execTestChain = newExecChain(t)
	}
	c := execTestChain
	cases := []struct {
		name string
		run  func()
	}{
		{"cosmos drain", c.cosmosDrain},
		{"evm drain", c.evmDrain},
		{"failed messages", c.failedMsgs},
		{"base fee", c.baseFeeRise},
		{"wasm drain", c.wasmDrain},
	}
	for _, tc := range cases {
		ok := t.Run(tc.name, func(t *testing.T) {
			c.t = t
			tc.run()
		})
		if !ok {
			// its txs may still be in the mempool
			break
		}
	}
}

// drain has spammer send its balance away and declare half the block in a tx
// it can then not pay for; txs makes that pair for a sequence. The node leaves
// the spam tx out of its proposal and gives the room to an honest one.
func (c *execChain) drain(spammer sdk.AccAddress, txs func(sequence uint64) (drain, spam []byte), inOrder bool) {
	t := c.t
	honestKey, _, honest := testdata.KeyTestPubAddr()
	c.fund(spammer, honest)

	drain, spam := txs(0)
	// a lower price than the spammer's, so that the node considers it last
	honestTx := c.tx(honestKey, 0, honestGas, 2*c.baseFee(), send(honest, honest, sdkmath.OneInt()))
	if inOrder {
		require.Zero(t, c.checkTx(drain))
		require.Zero(t, c.checkTx(spam), "CheckTx admits it")
	} else {
		require.NotZero(t, c.checkTx(spam), "queued behind the nonce gap")
		require.Zero(t, c.checkTx(drain))
	}
	require.Zero(t, c.checkTx(honestTx))

	require.Equal(t, ids(drain, honestTx), c.propose())
	require.Equal(t, ids(drain, honestTx), c.propose(), "a proposal leaves nothing behind for the next one")
	require.Equal(t, sdkmath.NewInt(execTestFunds), c.balance(spammer), "nor in the committed state")
	require.True(t, c.accepted(drain, honestTx))
	require.Zero(t, failed(c.finalize(drain, honestTx)))
	require.Empty(t, c.propose(), "the spam tx is not proposed later either")

	// had it been proposed, the block would have been accepted with it
	c.fund(spammer)
	drain, spam = txs(1)
	require.True(t, c.accepted(drain, spam), "ProcessProposal runs the ante handler only")
	results := c.finalize(drain, spam)
	require.Zero(t, results[0].Code, results[0].Log)
	require.NotZero(t, results[1].Code)
	require.True(t, c.balance(spammer).IsZero(), "and the spam tx would have paid nothing")
}

func (c *execChain) cosmosDrain() {
	key, _, spammer := testdata.KeyTestPubAddr()
	_, _, sink := testdata.KeyTestPubAddr()
	c.drain(spammer, func(sequence uint64) (drain, spam []byte) {
		price := 3 * c.baseFee()
		all := sdkmath.NewInt(execTestFunds).Sub(fee(sendGas, price))
		return c.tx(key, sequence, sendGas, price, send(spammer, sink, all)),
			c.tx(key, sequence+1, spamGas, price, send(spammer, spammer, sdkmath.OneInt()))
	}, true)
}

// In order, the EVM mempool turns the spam tx away, so it is sent first.
func (c *execChain) evmDrain() {
	const transferGas = 21_000
	spammer, key := utiltx.NewAddrKey()
	sink := utiltx.GenerateAddress()
	c.drain(spammer.Bytes(), func(nonce uint64) (drain, spam []byte) {
		price := 3 * c.baseFee()
		all := sdkmath.NewInt(execTestFunds).Sub(fee(transferGas, price))
		return c.evmTx(key, nonce, transferGas, price, sink, all),
			c.evmTx(key, nonce+1, spamGas, price, spammer, sdkmath.ZeroInt())
	}, false)
}

// A tx whose messages fail keeps its place, as it pays, and what its messages
// did is undone: the tx after it lives on funds the failed one moved away
// before failing.
func (c *execChain) failedMsgs() {
	t := c.t
	key, _, addr := testdata.KeyTestPubAddr()
	_, _, sink := testdata.KeyTestPubAddr()
	c.fund(addr)

	price := 2 * c.baseFee()
	all := sdkmath.NewInt(execTestFunds).Sub(fee(sendGas, price))
	noSuchCoin := banktypes.NewMsgSend(addr, sink, sdk.NewCoins(sdk.NewInt64Coin("nosuchcoin", 1)))
	fails := c.tx(key, 0, sendGas, price, send(addr, sink, all), noSuchCoin)
	next := c.tx(key, 1, sendGas, price, send(addr, sink, sdkmath.OneInt()))
	require.Zero(t, c.checkTx(fails))
	require.Zero(t, c.checkTx(next))

	require.Equal(t, ids(fails, next), c.propose())
	require.True(t, c.accepted(fails, next))
	results := c.finalize(fails, next)
	require.NotZero(t, results[0].Code, "the second message fails")
	require.Zero(t, results[1].Code, results[1].Log)
}

// A tx is priced at the base fee of a block that declares enough gas to raise
// it. In the next block the tx cannot pay, so the node does not propose it.
func (c *execChain) baseFeeRise() {
	t := c.t
	key, _, addr := testdata.KeyTestPubAddr()
	heavyKey, _, heavy := testdata.KeyTestPubAddr()
	c.fund(addr, heavy)

	heavyTx := c.tx(heavyKey, 0, execTestMaxGas*2/3, 2*c.baseFee(), send(heavy, addr, sdkmath.OneInt()))
	require.Zero(t, failed(c.finalize(heavyTx)))

	tx := c.tx(key, 0, sendGas, c.baseFee(), send(addr, heavy, sdkmath.OneInt()))
	require.Zero(t, c.checkTx(tx), "CheckTx still sees the old base fee")
	require.Empty(t, c.propose())

	// had it been proposed, the block would have been accepted with it
	require.True(t, c.accepted(tx))
	require.Equal(t, 1, failed(c.finalize(tx)))
	require.Equal(t, sdkmath.NewInt(execTestFunds+1), c.balance(addr), "and it would have paid nothing")

	// take it out of the mempool, where it turns valid again as the fee drops
	decoded, err := c.app.TxDecode(tx)
	require.NoError(t, err)
	require.NoError(t, c.app.Mempool().Remove(decoded))
}

// A tx uploads wasm code and instantiates it with all its sender has. The
// sender's next tx can then not pay, so the node does not propose it.
func (c *execChain) wasmDrain() {
	t := c.t
	const uploadGas = 10_000_000
	key, _, spammer := testdata.KeyTestPubAddr()
	c.fund(spammer)

	price := 2 * c.baseFee()
	codeID, err := c.app.WasmKeeper.PeekAutoIncrementID(c.committed(), wasmtypes.KeySequenceCodeID)
	require.NoError(t, err)
	all := sdkmath.NewInt(execTestFunds).Sub(fee(uploadGas, price))
	drain := c.tx(key, 0, uploadGas, price,
		&wasmtypes.MsgStoreCode{Sender: spammer.String(), WASMByteCode: wasmtestdata.HackatomContractWasm()},
		&wasmtypes.MsgInstantiateContract{
			Sender: spammer.String(),
			CodeID: codeID,
			Label:  "drain",
			Msg:    []byte(fmt.Sprintf(`{"verifier":%q,"beneficiary":%q}`, spammer.String(), spammer.String())),
			Funds:  sdk.NewCoins(sdk.NewCoin(FeeDenom, all)),
		},
	)
	spam := c.tx(key, 1, spamGas, price, send(spammer, spammer, sdkmath.OneInt()))
	require.Zero(t, c.checkTx(drain))
	require.Zero(t, c.checkTx(spam), "CheckTx admits it")

	require.Equal(t, ids(drain), c.propose())
	require.Zero(t, failed(c.finalize(drain)))
	require.True(t, c.balance(spammer).IsZero())
	require.Empty(t, c.propose(), "the spam tx is not proposed later either")
}

// Out of time, the node closes its proposal at the next tx that would fit,
// even an empty one: here the first tx took all the time and was left out.
func TestProposalExecOutOfTime(t *testing.T) {
	ctx := sdk.Context{}
	ts := &execTxSelector{
		logger:   log.NewNopLogger(),
		budget:   time.Nanosecond,
		begun:    true, // without a state branch, a tx would be taken as it comes
		executed: 1,
		spent:    time.Second,
	}
	tx := []byte("tx")

	require.False(t, ts.SelectTxForProposal(ctx, 1, 0, nil, tx), "a tx that does not fit is passed over")
	require.True(t, ts.SelectTxForProposal(ctx, 100, 0, nil, tx))
	require.Empty(t, ts.SelectedTxs(ctx))

	ts.Clear()
	require.Equal(t, &execTxSelector{logger: ts.logger, budget: time.Nanosecond}, ts)
}
