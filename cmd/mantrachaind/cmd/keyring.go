package cmd

import (
	"slices"

	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	evmhd "github.com/cosmos/evm/crypto/hd"
)

// keyringOptions are the CLI keyring's: evm's algorithms, as before, plus
// ML-DSA-65 (FIPS 204) post-quantum keys, which `keys add --key-type
// ml_dsa_65` derives with PQHD. Ledger devices keep evm's algorithms.
func keyringOptions() []keyring.Option {
	return []keyring.Option{evmhd.EthSecp256k1Option(), func(options *keyring.Options) {
		options.SupportedAlgos = append(slices.Clone(options.SupportedAlgos), sdkhd.MlDsa65BIP85)
	}}
}
