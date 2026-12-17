package app

import (
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

// mlDsa65Account checks that an ML-DSA-65 (post-quantum) account signs cosmos
// txs: the mempool takes its tx, the node proposes it, and the block executes
// it. It is a TestProposalExec case, the last so the earlier ones run on the
// chain they expect.
func (c *execChain) mlDsa65Account() {
	t := c.t

	ml, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	key := &ml
	from := sdk.AccAddress(key.PubKey().Address())
	to := sdk.AccAddress("mldsa-recipient_____")
	c.fund(from)

	// a send takes up to about 300k gas, more than sendGas: the ante reads and
	// writes the account with its 1952-byte pubkey, at per-byte store gas
	const mlDsaSendGas = 2 * sendGas
	amount := sdkmath.NewInt(1)
	simulated := c.simulate(key, 0, mlDsaSendGas, c.baseFee(), send(from, to, amount))
	tx := c.tx(key, 0, mlDsaSendGas, c.baseFee(), send(from, to, amount))
	require.Zero(t, c.checkTx(tx))
	require.Contains(t, c.propose(), ids(tx)[0])
	res := c.finalize(tx)
	require.Zero(t, res[0].Code, res[0].Log)
	require.Equal(t, amount, c.balance(to))
	// --gas auto covers the ML-DSA-65 signature, before and after the
	// account's pubkey is stored
	require.GreaterOrEqual(t, simulated, uint64(res[0].GasUsed))
	simulated = c.simulate(key, 1, mlDsaSendGas, c.baseFee(), send(from, to, amount))
	res = c.finalize(c.tx(key, 1, mlDsaSendGas, c.baseFee(), send(from, to, amount)))
	require.Zero(t, res[0].Code, res[0].Log)
	require.GreaterOrEqual(t, simulated, uint64(res[0].GasUsed))

	// the account's ML-DSA-65 pubkey is set by its first tx
	acc := c.app.AccountKeeper.GetAccount(c.committed(), from)
	require.IsType(t, &mldsa65.PubKey{}, acc.GetPubKey())
	require.Equal(t, uint64(2), acc.GetSequence())
	require.Equal(t, authtypes.DefaultSigVerifyCostMlDsa65, c.app.AccountKeeper.GetParams(c.committed()).SigVerifyCostMlDsa65)
}

// simulate returns the gas a `--gas auto` simulation reports: the tx carries
// the signer's pubkey but no signature.
func (c *execChain) simulate(key cryptotypes.PrivKey, sequence, gas uint64, gasPrice int64, msgs ...sdk.Msg) uint64 {
	c.t.Helper()
	b := c.app.TxConfig().NewTxBuilder()
	require.NoError(c.t, b.SetMsgs(msgs...))
	b.SetGasLimit(gas)
	b.SetFeeAmount(sdk.NewCoins(sdk.NewCoin(FeeDenom, fee(gas, gasPrice))))
	require.NoError(c.t, b.SetSignatures(signing.SignatureV2{
		PubKey:   key.PubKey(),
		Data:     &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT},
		Sequence: sequence,
	}))
	bz, err := c.app.TxConfig().TxEncoder()(b.GetTx())
	require.NoError(c.t, err)
	info, _, err := c.app.Simulate(bz)
	require.NoError(c.t, err)
	return info.GasUsed
}
