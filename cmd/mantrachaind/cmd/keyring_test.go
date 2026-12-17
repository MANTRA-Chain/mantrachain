package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MANTRA-Chain/mantrachain/v8/app"
	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	evmhd "github.com/cosmos/evm/crypto/hd"
)

func TestKeyringOptions(t *testing.T) {
	kr := keyring.NewInMemory(app.MakeEncodingConfig(t).Codec, keyringOptions()...)
	algos, ledgerAlgos := kr.SupportedAlgorithms()
	// evm's algorithms, as before, then ML-DSA-65; ledgers are unchanged
	require.Equal(t, append(slices.Clone(evmhd.SupportedAlgorithms), sdkhd.MlDsa65BIP85), algos)
	require.Equal(t, evmhd.SupportedAlgorithmsLedger, ledgerAlgos)

	// a new key gets the 24-word mnemonic PQHD needs
	path, err := sdkhd.CreateMlDsa65BIP85Path(60, 0, 0)
	require.NoError(t, err)
	record, mnemonic, err := kr.NewMnemonic("pq", keyring.English, path, keyring.DefaultBIP39Passphrase, sdkhd.MlDsa65BIP85)
	require.NoError(t, err)
	require.Len(t, strings.Fields(mnemonic), 24)
	pub, err := record.GetPubKey()
	require.NoError(t, err)
	require.IsType(t, &mldsa65.PubKey{}, pub)
}
