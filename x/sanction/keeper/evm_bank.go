package keeper

import (
	"context"

	errorsmod "cosmossdk.io/errors"
	"github.com/MANTRA-Chain/mantrachain/v8/x/sanction/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// EVMBankKeeper is the bank keeper the EVM keeper is built with.
//
// The EVM writes its balance changes to x/bank with UncheckedSetBalance,
// which skips bank send restrictions, so SendRestrictionFn never sees value
// leave a blacklisted account through the EVM: a call into a blacklisted
// contract that forwards its balance, a SELFDESTRUCT that pays one out, or
// any other EVM value transfer out of the account. EVMBankKeeper refuses a
// balance write that lowers a blacklisted account's balance, which fails the
// EVM call. Writes that raise it, such as incoming transfers, still go
// through.
//
// A delegation through the staking precompile is not such a write: staking
// debits the delegator with bank's DelegateCoins, which is not blocked for a
// blacklisted account on any path (see the README's send restriction notes).
//
// Every other method passes through. The virtual sends used for EVM fees
// already apply send restrictions.
type EVMBankKeeper struct {
	evmtypes.BankKeeper
	// sanction is read on every call, so it can point to a keeper that is
	// only assigned after the EVM keeper has been built.
	sanction *Keeper
}

var _ evmtypes.BankKeeper = EVMBankKeeper{}

// NewEVMBankKeeper wraps bk so that balance writes can't lower the balance of
// an account blacklisted in sanction.
func NewEVMBankKeeper(bk evmtypes.BankKeeper, sanction *Keeper) EVMBankKeeper {
	return EVMBankKeeper{BankKeeper: bk, sanction: sanction}
}

// UncheckedSetBalance sets addr's balance of amt's denom to amt, unless addr
// is blacklisted and amt is below its current balance.
//
// Like SendRestrictionFn, the lookups aren't charged gas, so EVM gas costs
// stay as they were.
func (k EVMBankKeeper) UncheckedSetBalance(ctx context.Context, addr sdk.AccAddress, amt sdk.Coin) error {
	blacklisted, err := k.sanction.isBlacklistedNoGas(ctx, addr)
	if err != nil {
		return err
	}
	if blacklisted {
		current := k.BankKeeper.GetBalance(noGasCtx(ctx), addr, amt.Denom)
		if amt.Amount.LT(current.Amount) {
			return errorsmod.Wrapf(types.ErrAccountBlacklisted, "%s is blacklisted and cannot send funds", addr)
		}
	}
	return k.BankKeeper.UncheckedSetBalance(ctx, addr, amt)
}
