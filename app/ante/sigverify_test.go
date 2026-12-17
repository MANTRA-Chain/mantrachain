package ante

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	evmante "github.com/cosmos/evm/ante"
	"github.com/cosmos/evm/crypto/ethsecp256k1"
)

func TestSigVerificationGasConsumer(t *testing.T) {
	params := authtypes.DefaultParams()
	ml, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	mlPub := ml.PubKey()
	eth, err := ethsecp256k1.GenerateKey()
	require.NoError(t, err)
	ethPub := eth.PubKey()
	single := &signing.SingleSignatureData{}

	// a multisig of the keys, with the bits of signers set
	multi := func(signers ...bool) signing.SignatureV2 {
		pubkeys := []cryptotypes.PubKey{mlPub, ethPub}
		bits := cryptotypes.NewCompactBitArray(len(pubkeys))
		data := &signing.MultiSignatureData{BitArray: bits}
		for i, signed := range signers {
			if signed {
				bits.SetIndex(i, true)
				data.Signatures = append(data.Signatures, single)
			}
		}
		return signing.SignatureV2{PubKey: kmultisig.NewLegacyAminoPubKey(1, pubkeys), Data: data}
	}
	malformed := func(bits *cryptotypes.CompactBitArray, sigs int) signing.SignatureV2 {
		data := &signing.MultiSignatureData{BitArray: bits}
		for range sigs {
			data.Signatures = append(data.Signatures, single)
		}
		return signing.SignatureV2{PubKey: kmultisig.NewLegacyAminoPubKey(1, []cryptotypes.PubKey{mlPub, ethPub}), Data: data}
	}

	cases := []struct {
		name    string
		sig     signing.SignatureV2
		gas     uint64
		wantErr bool
	}{
		{"ml-dsa-65", signing.SignatureV2{PubKey: mlPub, Data: single}, params.SigVerifyCostMlDsa65, false},
		{"eth_secp256k1, as evm", signing.SignatureV2{PubKey: ethPub, Data: single}, evmante.Secp256k1VerifyCost, false},
		{"ed25519, rejected as by evm", signing.SignatureV2{PubKey: ed25519.GenPrivKey().PubKey(), Data: single}, params.SigVerifyCostED25519, true},
		{"multisig of both", multi(true, true), params.SigVerifyCostMlDsa65 + evmante.Secp256k1VerifyCost, false},
		{"multisig, ml-dsa-65 member only", multi(true, false), params.SigVerifyCostMlDsa65, false},
		// the tx sets the bit array, so it may not match the keys or signatures
		{"multisig, short bit array", malformed(bitsOf(true), 1), 0, true},
		{"multisig, bit array longer than the keys", malformed(bitsOf(false, false, false, true), 1), 0, true},
		{"multisig, more bits than signatures", malformed(bitsOf(true, true), 1), params.SigVerifyCostMlDsa65, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meter := storetypes.NewInfiniteGasMeter()
			err := SigVerificationGasConsumer(meter, tc.sig, params)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.gas, meter.GasConsumed())
		})
	}
}

// TestSigVerificationGasConsumerMatchesEvm checks that every key type but
// ML-DSA-65 costs and fails exactly as with evm's consumer, which is what the
// app used before, for a well-formed multisig.
func TestSigVerificationGasConsumerMatchesEvm(t *testing.T) {
	params := authtypes.DefaultParams()
	eth, err := ethsecp256k1.GenerateKey()
	require.NoError(t, err)
	ethPub := eth.PubKey()
	secpPub := secp256k1.GenPrivKey().PubKey()
	edPub := ed25519.GenPrivKey().PubKey()
	single := &signing.SingleSignatureData{}

	multi := func(pubkeys []cryptotypes.PubKey, signers ...bool) signing.SignatureV2 {
		bits := cryptotypes.NewCompactBitArray(len(signers))
		data := &signing.MultiSignatureData{BitArray: bits}
		for i, signed := range signers {
			if signed {
				bits.SetIndex(i, true)
				data.Signatures = append(data.Signatures, single)
			}
		}
		return signing.SignatureV2{PubKey: kmultisig.NewLegacyAminoPubKey(1, pubkeys), Data: data}
	}
	keys := []cryptotypes.PubKey{ethPub, secpPub, edPub}

	cases := map[string]signing.SignatureV2{
		"eth_secp256k1":             {PubKey: ethPub, Data: single},
		"secp256k1":                 {PubKey: secpPub, Data: single},
		"ed25519":                   {PubKey: edPub, Data: single},
		"multisig, eth and secp":    multi(keys, true, true, false),
		"multisig, with ed25519":    multi(keys, true, true, true),
		"multisig, none signed":     multi(keys, false, false, false),
		"multisig, single sig data": {PubKey: kmultisig.NewLegacyAminoPubKey(1, keys), Data: single},
		"multisig of a multisig":    {PubKey: kmultisig.NewLegacyAminoPubKey(1, []cryptotypes.PubKey{kmultisig.NewLegacyAminoPubKey(1, keys[:2])}), Data: &signing.MultiSignatureData{BitArray: bitsOf(true), Signatures: []signing.SignatureData{multi(keys[:2], true, true).Data}}},
	}
	for name, sig := range cases {
		t.Run(name, func(t *testing.T) {
			ours, evms := storetypes.NewInfiniteGasMeter(), storetypes.NewInfiniteGasMeter()
			ourErr := SigVerificationGasConsumer(ours, sig, params)
			evmErr := evmante.SigVerificationGasConsumer(evms, sig, params)
			require.Equal(t, evms.GasConsumed(), ours.GasConsumed())
			if evmErr == nil {
				require.NoError(t, ourErr)
			} else {
				require.EqualError(t, ourErr, evmErr.Error())
			}
		})
	}
}

func bitsOf(signers ...bool) *cryptotypes.CompactBitArray {
	bits := cryptotypes.NewCompactBitArray(len(signers))
	for i, signed := range signers {
		bits.SetIndex(i, signed)
	}
	return bits
}
