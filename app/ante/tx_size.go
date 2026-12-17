package ante

import (
	"encoding/hex"
	"slices"

	errorsmod "cosmossdk.io/errors"
	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"
	"github.com/cosmos/cosmos-sdk/codec/legacy"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256r1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authante "github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/cosmos/cosmos-sdk/x/auth/migrations/legacytx"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

// the sdk's simulation placeholders
var simSecp256k1Pubkey = func() *secp256k1.PubKey {
	bz, _ := hex.DecodeString("035AD6810A47F073553FF30D2FCC7E0D3B1C0B74B61A1AAA2582344037151E143A")
	return &secp256k1.PubKey{Key: bz}
}()

const simSecp256k1SigSize = 64

// ConsumeTxSizeGasDecorator is the sdk's, except that when simulating it sizes
// a missing signature for the signer's key type, so `--gas auto` covers an
// ML-DSA-65 one, and reads the tx's pubkey if the account has none stored yet.
// Ported from cosmos/cosmos-sdk#26865.
//
// TODO: use the sdk's once cosmos/cosmos-sdk#26984, the same fix, is released.
type ConsumeTxSizeGasDecorator struct {
	ak authante.AccountKeeper
}

func NewConsumeGasForTxSizeDecorator(ak authante.AccountKeeper) ConsumeTxSizeGasDecorator {
	return ConsumeTxSizeGasDecorator{ak: ak}
}

func (cgts ConsumeTxSizeGasDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	sigTx, ok := tx.(authsigning.SigVerifiableTx)
	if !ok {
		return ctx, errorsmod.Wrap(sdkerrors.ErrTxDecode, "invalid tx type")
	}
	params := cgts.ak.GetParams(ctx)

	ctx.GasMeter().ConsumeGas(params.TxSizeCostPerByte*storetypes.Gas(len(ctx.TxBytes())), "txSize")

	if simulate {
		sigs, err := sigTx.GetSignaturesV2()
		if err != nil {
			return ctx, err
		}
		n := len(sigs)

		signers, err := sigTx.GetSigners()
		if err != nil {
			return sdk.Context{}, err
		}

		for i, signer := range signers {
			if i < n && !isIncompleteSignature(sigs[i].Data) {
				continue
			}

			var pubkey cryptotypes.PubKey
			acc := cgts.ak.GetAccount(ctx, signer)
			switch {
			case acc != nil && acc.GetPubKey() != nil:
				pubkey = acc.GetPubKey()
			case i < n && sigs[i].PubKey != nil:
				pubkey = sigs[i].PubKey
			default:
				pubkey = simSecp256k1Pubkey
			}

			ctx.GasMeter().ConsumeGas(params.TxSizeCostPerByte*simSigTxSize(pubkey, params.TxSigLimit), "txSize")
		}
	}

	return next(ctx, tx, simulate)
}

// simSigTxSize estimates the bytes a missing signature for pubkey adds to a tx.
func simSigTxSize(pubkey cryptotypes.PubKey, txSigLimit uint64) storetypes.Gas {
	// legacy amino doesn't register secp256r1, whose encoded sizes are those
	// of secp256k1
	encodingPubKey := pubkey
	if _, ok := pubkey.(*secp256r1.PubKey); ok {
		encodingPubKey = simSecp256k1Pubkey
	}
	stdSigSize := func(sigSize int) storetypes.Gas {
		simSig := legacytx.StdSignature{ //nolint:staticcheck // SA1019: legacytx.StdSignature is deprecated
			Signature: make([]byte, sigSize),
			PubKey:    encodingPubKey,
		}
		return storetypes.Gas(len(legacy.Cdc.MustMarshal(simSig)) + 6)
	}

	cost := stdSigSize(simSecp256k1SigSize)
	// a multisig is estimated for the maximum number of signers
	if _, ok := pubkey.(*kmultisig.LegacyAminoPubKey); ok {
		cost *= txSigLimit
	}
	if sigSize := simSigSize(pubkey); sigSize > simSecp256k1SigSize {
		cost = max(cost, stdSigSize(sigSize))
	}
	return cost
}

// simSigSize is an upper bound on the signature bytes of pubkey.
func simSigSize(pubkey cryptotypes.PubKey) int {
	switch pk := pubkey.(type) {
	case *mldsa65.PubKey:
		return cmtmldsa65.SignatureSize
	case *kmultisig.LegacyAminoPubKey:
		size := 0
		for _, sub := range pk.GetPubKeys() {
			size += simSigSize(sub)
		}
		return size
	default:
		return simSecp256k1SigSize
	}
}

func isIncompleteSignature(data signing.SignatureData) bool {
	if data == nil {
		return true
	}
	switch data := data.(type) {
	case *signing.SingleSignatureData:
		return len(data.Signature) == 0
	case *signing.MultiSignatureData:
		return len(data.Signatures) == 0 || slices.ContainsFunc(data.Signatures, isIncompleteSignature)
	}
	return false
}
