package keeper

import (
	"context"

	errorsmod "cosmossdk.io/errors"
	"github.com/MANTRA-Chain/mantrachain/v8/x/sanction/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

var _ banktypes.SendRestrictionFn = Keeper{}.SendRestrictionFn

// SendRestrictionFn is a bank send restriction that stops coins leaving a
// blacklisted address. The ante handler only stops a blacklisted account
// signing txs; this also covers sends that never pass through it, such as
// ICA host txs, authz executed by a contract, and ERC20 precompile
// transferFrom on an earlier allowance. EVM balance writes skip send
// restrictions; EVMBankKeeper covers those.
//
// Module accounts can't be sanctioned, so this never blocks one.
//
// The lookup isn't charged gas, so transfer gas costs stay as they were.
func (k Keeper) SendRestrictionFn(ctx context.Context, fromAddr, toAddr sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
	has, err := k.isBlacklistedNoGas(ctx, fromAddr)
	if err != nil {
		return nil, err
	}
	if has {
		return nil, errorsmod.Wrapf(types.ErrAccountBlacklisted, "%s is blacklisted and cannot send funds", fromAddr)
	}
	return toAddr, nil
}

// isBlacklistedNoGas reports whether addr is blacklisted, without charging
// the lookup to ctx's gas meter.
func (k Keeper) isBlacklistedNoGas(ctx context.Context, addr sdk.AccAddress) (bool, error) {
	return k.BlacklistAccounts.Has(noGasCtx(ctx), addr.String())
}

// noGasCtx returns ctx with an infinite gas meter of its own, so reads made
// with it aren't charged to ctx's gas meter.
func noGasCtx(ctx context.Context) sdk.Context {
	return sdk.UnwrapSDKContext(ctx).WithGasMeter(storetypes.NewInfiniteGasMeter())
}
