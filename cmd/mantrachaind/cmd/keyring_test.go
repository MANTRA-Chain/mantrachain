package cmd

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MANTRA-Chain/mantrachain/v8/app"
	"github.com/cosmos/cosmos-sdk/client"
	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/evm/crypto/ethsecp256k1"
	evmhd "github.com/cosmos/evm/crypto/hd"
)

func TestKeyringOptions(t *testing.T) {
	cdc := app.MakeEncodingConfig(t).Codec
	kr := keyring.NewInMemory(cdc, keyringOptions()...)

	algos, ledgerAlgos := kr.SupportedAlgorithms()
	// evm's algorithms, as before, then ML-DSA-65; ledgers are unchanged
	want := append(append(keyring.SigningAlgoList{}, evmhd.SupportedAlgorithms...), sdkhd.MlDsa65)
	require.Equal(t, want, algos)
	require.Equal(t, evmhd.SupportedAlgorithmsLedger, ledgerAlgos)
	require.Len(t, evmhd.SupportedAlgorithms, len(want)-1, "evm's list must not be modified")

	path := sdk.GetConfig().GetFullBIP44Path()
	eth, _, err := kr.NewMnemonic("eth", keyring.English, path, keyring.DefaultBIP39Passphrase, evmhd.EthSecp256k1)
	require.NoError(t, err)
	ml, mnemonic, err := kr.NewMnemonic("ml", keyring.English, path, keyring.DefaultBIP39Passphrase, sdkhd.MlDsa65)
	require.NoError(t, err)

	ethPub, err := eth.GetPubKey()
	require.NoError(t, err)
	require.IsType(t, &ethsecp256k1.PubKey{}, ethPub)
	mlPub, err := ml.GetPubKey()
	require.NoError(t, err)
	require.IsType(t, &mldsa65.PubKey{}, mlPub)

	// the mnemonic recovers the same ML-DSA-65 key
	recovered, err := keyring.NewInMemory(cdc, keyringOptions()...).NewAccount("recovered", mnemonic, keyring.DefaultBIP39Passphrase, path, sdkhd.MlDsa65)
	require.NoError(t, err)
	recoveredPub, err := recovered.GetPubKey()
	require.NoError(t, err)
	require.True(t, mlPub.Equals(recoveredPub))

	// and signs with it
	msg := []byte("post-quantum")
	sig, _, err := kr.Sign("ml", msg, signing.SignMode_SIGN_MODE_DIRECT)
	require.NoError(t, err)
	require.True(t, mlPub.VerifySignature(msg, sig))
}

// TestKeysAddMlDsa65 runs `keys add --key-type ml_dsa_65`, whose evm command
// would refuse the algorithm.
func TestKeysAddMlDsa65(t *testing.T) {
	enc := app.MakeEncodingConfig(t)
	home := t.TempDir()
	clientCtx := client.Context{}.
		WithCodec(enc.Codec).
		WithInterfaceRegistry(enc.InterfaceRegistry).
		WithHomeDir(home).
		WithKeyringDir(home).
		WithInput(strings.NewReader("")).
		WithOutput(io.Discard)

	cmd := keyCommands()
	cmd.SetArgs([]string{"add", "pq", "--key-type", string(sdkhd.MlDsa65Type), "--keyring-backend", keyring.BackendTest, "--home", home})
	cmd.SetOut(io.Discard)
	require.NoError(t, cmd.ExecuteContext(context.WithValue(context.Background(), client.ClientContextKey, &clientCtx)))

	kr, err := keyring.New("mantrachain", keyring.BackendTest, home, nil, enc.Codec, keyringOptions()...)
	require.NoError(t, err)
	record, err := kr.Key("pq")
	require.NoError(t, err)
	pub, err := record.GetPubKey()
	require.NoError(t, err)
	require.IsType(t, &mldsa65.PubKey{}, pub)
}
