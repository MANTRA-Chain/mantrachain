package app

import (
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	sdk "github.com/cosmos/cosmos-sdk/types"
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

	// an ML-DSA-65 signature and pubkey make the tx about 5.6 KB, whose
	// per-byte gas exceeds sendGas
	const mlDsaSendGas = 2 * sendGas
	amount := sdkmath.NewInt(1)
	tx := c.tx(key, 0, mlDsaSendGas, c.baseFee(), send(from, to, amount))
	require.Zero(t, c.checkTx(tx))
	require.Contains(t, c.propose(), ids(tx)[0])
	res := c.finalize(tx)
	require.Zero(t, res[0].Code, res[0].Log)
	require.Equal(t, amount, c.balance(to))

	// the account's ML-DSA-65 pubkey is set by its first tx
	acc := c.app.AccountKeeper.GetAccount(c.committed(), from)
	require.IsType(t, &mldsa65.PubKey{}, acc.GetPubKey())
	require.Equal(t, uint64(1), acc.GetSequence())
	require.Equal(t, authtypes.DefaultSigVerifyCostMlDsa65, c.app.AccountKeeper.GetParams(c.committed()).SigVerifyCostMlDsa65)
}
