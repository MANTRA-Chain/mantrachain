package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/MANTRA-Chain/mantrachain/v8/app"
	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmhd "github.com/cosmos/evm/crypto/hd"
)

func TestKeyringOptions(t *testing.T) {
	kr := keyring.NewInMemory(app.MakeEncodingConfig(t).Codec, keyringOptions()...)
	algos, ledgerAlgos := kr.SupportedAlgorithms()
	// evm's algorithms, as before, then ML-DSA-65; ledgers are unchanged
	require.Equal(t, append(slices.Clone(evmhd.SupportedAlgorithms), mlDsa65PQHD), algos)
	require.Equal(t, evmhd.SupportedAlgorithmsLedger, ledgerAlgos)

	// a new key gets the 24-word mnemonic PQHD needs
	record, mnemonic, err := kr.NewMnemonic("pq", keyring.English, sdk.GetConfig().GetFullBIP44Path(), keyring.DefaultBIP39Passphrase, mlDsa65PQHD)
	require.NoError(t, err)
	require.Len(t, strings.Fields(mnemonic), 24)
	pub, err := record.GetPubKey()
	require.NoError(t, err)
	require.IsType(t, &mldsa65.PubKey{}, pub)
}

// TestMlDsa65PQHD checks the derivation against PQHD's scheme-201 vectors,
// https://github.com/pqdh/pqhd/blob/befdce14cecbb5d485d3239982bfa5b207cdb922/test-vectors/201.json,
// and that the key isn't the secp256k1 key of the same path, as the sdk's is.
func TestMlDsa65PQHD(t *testing.T) {
	const (
		art   = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art"
		trezr = "abandon amount liar amount expire adjust cage candy arch gather drum bullet absurd math era live bid rhythm alien crouch range attend journey unaware"
	)
	for _, tc := range []struct {
		mnemonic, passphrase     string
		coinType, account, index uint32
		seed, pubKeySHA256       string
	}{
		{art, "", 0, 0, 0, "697e4b5b98e2895499e18d47cfa0b3c22d3511572d5cc2cb09a4a11a58aa0f3b", "5081640742ee9dbd3d277b107a642979fb8d251e0ceb23419901c08a8bd0710e"},
		{art, "", 133, 0, 0, "6ec23681af7d459a2f32d163ca6cdb54796e778aa1fc529315c1c28283d13154", "481323fde2c4cf65f148856184ba915ee87b135b5c14dc02d1cfa3222f60a4b6"},
		{art, "", 60, 1, 7, "e6e89f0dbd34647352164f8b6275f06219a78f27ff361b9ed6c3cc6ce61c5d44", "e18897fc498f18b9ceb794f2a7a3b973a15c11875cb1f302defc8ad21b1fe2ca"},
		{trezr, "TREZOR", 0, 0, 0, "421fffa578cc9df36ca2c3f2207ae77a0640f278929a23b508ead6e0cb1eb945", "a79ff03daf6e6a61413d96ad40f6699a7aa728857fb97b481565f7827a244112"},
		{trezr, "TREZOR", 133, 0, 0, "6080f388689258575a759958868580bc7f911eaa4f8253dfded17e4e07a6f56c", "63bfb7f23b161a83c380b19e6aa789567f56f4549c30001a2a4c364ad278a474"},
		{trezr, "TREZOR", 60, 1, 7, "d685ea180d39eb8f1701290867c977b3971adedb95ff3642f34c5ecf55bda58f", "cdfa38cc205b34dd8d2c4319157035b31eec9454634afb5e76ac4c732c6ea050"},
		{trezr, "café", 0, 0, 0, "1286d01164e55bae854a71755c3120fbafee9e6a5a67f218206368bca58fd58f", "bb820376bd9a3673ad92b46fa475c8d0dac2bd6bae6773ba5d9d26e18d0e8126"},
		{trezr, "café", 133, 0, 0, "7be622c1a061122d52799d68824ff5ab32f810d890ab482ea1d0d6164cc3e3ac", "cb5d2ea1f276fc7823a69b7fcbf81cd0aae0edfdb710de8532b2f47f00290b52"},
		{trezr, "café", 60, 1, 7, "773160f08f19df822b3bd24ceba7be090ab892e38f24c36efaf49353fa1c4c2c", "9153ccc293ba1816810512c02eabd51003b2b5a0d719f04cda39d746d5593d4b"},
	} {
		path := fmt.Sprintf("m/44'/%d'/%d'/0/%d", tc.coinType, tc.account, tc.index)
		seed, err := mlDsa65PQHD.Derive()(tc.mnemonic, tc.passphrase, path)
		require.NoError(t, err, path)
		require.Equal(t, tc.seed, hex.EncodeToString(seed), path)
		pubKeyHash := sha256.Sum256(mlDsa65PQHD.Generate()(seed).PubKey().Bytes())
		require.Equal(t, tc.pubKeySHA256, hex.EncodeToString(pubKeyHash[:]), path)

		eth, err := evmhd.EthSecp256k1.Derive()(tc.mnemonic, tc.passphrase, path)
		require.NoError(t, err)
		legacy, err := sdkhd.MlDsa65.Derive()(tc.mnemonic, tc.passphrase, path)
		require.NoError(t, err)
		require.Equal(t, eth, legacy)
		require.NotEqual(t, eth, seed)
	}

	_, err := mlDsa65PQHD.Derive()(strings.Repeat("abandon ", 11)+"about", "", "m/44'/60'/0'/0/0")
	require.ErrorIs(t, err, errMlDsa65Mnemonic)
	_, err = mlDsa65PQHD.Derive()(art, "", "m/44'/60'/0'/1/0")
	require.Error(t, err)
}
