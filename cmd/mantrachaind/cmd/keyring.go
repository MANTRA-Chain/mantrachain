package cmd

import (
	"crypto/hmac"
	"crypto/sha3"
	"crypto/sha512"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	evmhd "github.com/cosmos/evm/crypto/hd"
	"github.com/cosmos/go-bip39"
	"golang.org/x/text/unicode/norm"
)

// mlDsa65PQHD derives ML-DSA-65 keys with PQHD (https://pqhd.projecteleven.com):
// hardened BIP32 to m/83696968'/505153'/coin_type'/201'/account'/index', BIP85,
// then SHAKE256. The sdk's hd.MlDsa65 seeds the key with the secp256k1 key of
// the same BIP44 path, so a mnemonic shared with an Ethereum wallet would make
// it only as strong as ECDSA. Ported from cosmos/cosmos-sdk#26872; use the
// sdk's once released.
var mlDsa65PQHD = mlDsa65PQHDAlgo{}

var errMlDsa65Mnemonic = errors.New("ML-DSA-65 keys need a 24-word mnemonic")

type mlDsa65PQHDAlgo struct{}

func (mlDsa65PQHDAlgo) Name() sdkhd.PubKeyType { return sdkhd.MlDsa65Type }

func (mlDsa65PQHDAlgo) Generate() sdkhd.GenerateFn { return sdkhd.MlDsa65.Generate() }

// Derive takes the BIP44 path `keys add` builds from --coin-type, --account
// and --index.
func (mlDsa65PQHDAlgo) Derive() sdkhd.DeriveFn {
	return func(mnemonic, bip39Passphrase, hdPath string) ([]byte, error) {
		params, err := sdkhd.NewParamsFromPath(hdPath)
		if err != nil {
			return nil, err
		}
		if params.Change {
			return nil, fmt.Errorf("ML-DSA-65 keys have no change level: %s", hdPath)
		}
		words := strings.Fields(norm.NFKD.String(mnemonic))
		if len(words) != 24 {
			return nil, errMlDsa65Mnemonic
		}
		seed, err := bip39.NewSeedWithErrorChecking(strings.Join(words, " "), norm.NFKD.String(bip39Passphrase))
		if err != nil {
			return nil, err
		}
		master, chainCode := sdkhd.ComputeMastersFromSeed(seed)
		path := fmt.Sprintf("m/83696968'/505153'/%d'/201'/%d'/%d'", params.CoinType, params.Account, params.AddressIndex)
		key, err := sdkhd.DerivePrivateKeyForPath(master, chainCode, path)
		if err != nil {
			return nil, err
		}
		entropy := hmac.New(sha512.New, []byte("bip-entropy-from-k"))
		_, _ = entropy.Write(key)
		return sha3.SumSHAKE256(entropy.Sum(nil), 32), nil
	}
}

// keyringOptions are the CLI keyring's: evm's algorithms, as before, plus
// ML-DSA-65 (FIPS 204) post-quantum keys for `keys add --key-type ml_dsa_65`.
// Ledger devices keep evm's algorithms.
func keyringOptions() []keyring.Option {
	return []keyring.Option{evmhd.EthSecp256k1Option(), func(options *keyring.Options) {
		options.SupportedAlgos = append(slices.Clone(options.SupportedAlgos), mlDsa65PQHD)
	}}
}
