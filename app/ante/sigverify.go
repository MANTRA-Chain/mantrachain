package ante

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authante "github.com/cosmos/cosmos-sdk/x/auth/ante"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	evmante "github.com/cosmos/evm/ante"
)

var _ authante.SignatureVerificationGasConsumer = SigVerificationGasConsumer

// SigVerificationGasConsumer is cosmos/evm's SigVerificationGasConsumer plus
// the ML-DSA-65 (FIPS 204) post-quantum account keys of cosmos-sdk v0.55,
// which evm's rejects as an unsupported key type. An ML-DSA-65 signature
// costs the x/auth SigVerifyCostMlDsa65 param, as in the sdk's default
// consumer. Multisigs are handled here so that their ML-DSA-65 members are
// accepted too; every other key type goes to evm's consumer.
func SigVerificationGasConsumer(meter storetypes.GasMeter, sig signing.SignatureV2, params authtypes.Params) error {
	switch pubkey := sig.PubKey.(type) {
	case *mldsa65.PubKey:
		meter.ConsumeGas(params.SigVerifyCostMlDsa65, "ante verify: ml_dsa_65")
		return nil
	case multisig.PubKey:
		multisignature, ok := sig.Data.(*signing.MultiSignatureData)
		if !ok {
			return fmt.Errorf("expected %T, got, %T", &signing.MultiSignatureData{}, sig.Data)
		}
		return consumeMultisignatureVerificationGas(meter, multisignature, pubkey, params, sig.Sequence)
	default:
		return evmante.SigVerificationGasConsumer(meter, sig, params)
	}
}

// consumeMultisignatureVerificationGas is evm's
// ConsumeMultisignatureVerificationGas, recursing into this package's consumer
// instead of evm's, with the sdk's checks on the tx-set bit array, against
// which evm's indexes out of range.
func consumeMultisignatureVerificationGas(
	meter storetypes.GasMeter, sig *signing.MultiSignatureData, pubkey multisig.PubKey,
	params authtypes.Params, accSeq uint64,
) error {
	size := sig.BitArray.Count()
	pubKeys := pubkey.GetPubKeys()
	if len(pubKeys) != size {
		return fmt.Errorf("bit array size is incorrect, expecting: %d", len(pubKeys))
	}
	sigIndex := 0
	for i := 0; i < size; i++ {
		if !sig.BitArray.GetIndex(i) {
			continue
		}
		if sigIndex >= len(sig.Signatures) {
			return fmt.Errorf("signature size is incorrect %d", len(sig.Signatures))
		}
		sigV2 := signing.SignatureV2{
			PubKey:   pubKeys[i],
			Data:     sig.Signatures[sigIndex],
			Sequence: accSeq,
		}
		if err := SigVerificationGasConsumer(meter, sigV2, params); err != nil {
			return err
		}
		sigIndex++
	}
	return nil
}
