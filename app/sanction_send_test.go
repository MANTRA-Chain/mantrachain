package app

import (
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	sanctionkeeper "github.com/MANTRA-Chain/mantrachain/v8/x/sanction/keeper"
	sanctiontypes "github.com/MANTRA-Chain/mantrachain/v8/x/sanction/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktestutil "github.com/cosmos/cosmos-sdk/x/bank/testutil"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

func sendCoins(amt int64) sdk.Coins { return sdk.NewCoins(sdk.NewInt64Coin(FeeDenom, amt)) }

// sanctionSendCtx funds a sanctioned and a clean account.
func sanctionSendCtx(t *testing.T) (*App, sdk.Context, sdk.AccAddress, sdk.AccAddress) {
	t.Helper()
	app, ctx, _, addOnly := sanctionAppCtx(t)
	require.NoError(t, app.BankKeeper.SetParams(ctx, banktypes.DefaultParams()))
	app.AccountKeeper.GetModuleAccount(ctx, minttypes.ModuleName)

	sanctioned := sdk.MustAccAddressFromBech32(sanctionTestAddr(1))
	clean := sdk.MustAccAddressFromBech32(sanctionTestAddr(2))
	require.NoError(t, banktestutil.FundAccount(ctx, app.BankKeeper, sanctioned, sendCoins(1000)))
	require.NoError(t, banktestutil.FundAccount(ctx, app.BankKeeper, clean, sendCoins(1000)))

	msg := sanctiontypes.NewMsgSanctionAddresses(addOnly, []string{sanctioned.String()}, "rule drain-v1")
	_, err := app.MsgServiceRouter().Handler(msg)(ctx, msg)
	require.NoError(t, err)
	return app, ctx, sanctioned, clean
}

// TestSanctionBlocksBankSends checks coins can't leave a sanctioned account by
// any bank path, including messages routed without the ante handler, as ICA
// host txs and contract-dispatched authz are. It can still receive.
func TestSanctionBlocksBankSends(t *testing.T) {
	app, ctx, sanctioned, clean := sanctionSendCtx(t)

	err := app.BankKeeper.SendCoins(ctx, sanctioned, clean, sendCoins(1))
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)

	// Module sends from the account, as fees, IBC escrow and burns use.
	err = app.BankKeeper.SendCoinsFromAccountToModule(ctx, sanctioned, distrtypes.ModuleName, sendCoins(1))
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)

	// MsgMultiSend's input side.
	err = app.BankKeeper.InputOutputCoins(ctx,
		banktypes.NewInput(sanctioned, sendCoins(1)),
		[]banktypes.Output{banktypes.NewOutput(clean, sendCoins(1))})
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)

	// A MsgSend executed straight through the router.
	send := banktypes.NewMsgSend(sanctioned, clean, sendCoins(1))
	_, err = app.MsgServiceRouter().Handler(send)(ctx, send)
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)

	require.Equal(t, sdkmath.NewInt(1000), app.BankKeeper.GetBalance(ctx, sanctioned, FeeDenom).Amount)

	// Receiving is unaffected.
	require.NoError(t, app.BankKeeper.SendCoins(ctx, clean, sanctioned, sendCoins(5)))
	require.Equal(t, sdkmath.NewInt(1005), app.BankKeeper.GetBalance(ctx, sanctioned, FeeDenom).Amount)

	// Clean accounts send as normal.
	require.NoError(t, app.BankKeeper.SendCoins(ctx, clean, sdk.MustAccAddressFromBech32(sanctionTestAddr(3)), sendCoins(1)))
}

// TestUnsanctionRestoresSends checks an account can send again once it's
// taken off the list.
func TestUnsanctionRestoresSends(t *testing.T) {
	app, ctx, sanctioned, clean := sanctionSendCtx(t)
	require.ErrorIs(t, app.BankKeeper.SendCoins(ctx, sanctioned, clean, sendCoins(1)), sanctiontypes.ErrAccountBlacklisted)

	gov := authtypes.NewModuleAddress(govtypes.ModuleName).String()
	msg := sanctiontypes.NewMsgUnsanctionAddresses(gov, []string{sanctioned.String()}, "lifted")
	_, err := app.MsgServiceRouter().Handler(msg)(ctx, msg)
	require.NoError(t, err)

	require.NoError(t, app.BankKeeper.SendCoins(ctx, sanctioned, clean, sendCoins(1)))
}

// TestSanctionBlocksEVMBalanceSpend checks the EVM can't lower a sanctioned
// account's balance either. Value transfers and precompile transfers out of
// an account all end in this burn when the state commits.
func TestSanctionBlocksEVMBalanceSpend(t *testing.T) {
	app, ctx, sanctioned, clean := sanctionSendCtx(t)

	err := app.EVMKeeper.SetBalance(ctx, common.BytesToAddress(sanctioned), uint256.NewInt(400))
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)
	require.Equal(t, sdkmath.NewInt(1000), app.BankKeeper.GetBalance(ctx, sanctioned, FeeDenom).Amount)

	// Raising its balance, as an incoming transfer does, still works.
	require.NoError(t, app.EVMKeeper.SetBalance(ctx, common.BytesToAddress(sanctioned), uint256.NewInt(1500)))
	require.Equal(t, sdkmath.NewInt(1500), app.BankKeeper.GetBalance(ctx, sanctioned, FeeDenom).Amount)

	require.NoError(t, app.EVMKeeper.SetBalance(ctx, common.BytesToAddress(clean), uint256.NewInt(400)))
}

// Contract code that sends the contract's whole balance to its caller, by a
// value CALL or by SELFDESTRUCT (post-Cancun it only moves the balance).
var (
	payCallerByCall     = []byte{0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x47, 0x33, 0x5a, 0xf1, 0x00} // CALL(gas, caller, selfbalance, 0, 0, 0, 0)
	payCallerBySuicide  = []byte{0x33, 0xff}                                                                   // SELFDESTRUCT(caller)
	evmSpendTestGasCap  = uint64(200_000)
	evmSpendTestBalance = int64(1000)
)

// callContract runs one EVM call from caller to contract, committing the
// state, as the EVM does for a tx or a native module's call.
func callContract(t *testing.T, app *App, ctx sdk.Context, caller, contract common.Address) error {
	t.Helper()
	stateDB := statedb.New(ctx, app.EVMKeeper, statedb.NewEmptyTxConfig())
	_, err := app.EVMKeeper.ApplyMessage(ctx, stateDB, core.Message{
		From:            caller,
		To:              &contract,
		Value:           big.NewInt(0),
		GasLimit:        evmSpendTestGasCap,
		GasPrice:        big.NewInt(0),
		GasFeeCap:       big.NewInt(0),
		GasTipCap:       big.NewInt(0),
		SkipNonceChecks: true,
	}, nil, true, false, false)
	return err
}

// deployPayer installs code at a funded contract address.
func deployPayer(t *testing.T, app *App, ctx sdk.Context, addr common.Address, code []byte) {
	t.Helper()
	hash := crypto.Keccak256Hash(code)
	app.EVMKeeper.SetCode(ctx, hash.Bytes(), code)
	app.AccountKeeper.SetAccount(ctx, app.AccountKeeper.NewAccountWithAddress(ctx, addr.Bytes()))
	app.EVMKeeper.SetCodeHash(ctx, addr.Bytes(), hash.Bytes())
	require.NoError(t, banktestutil.FundAccount(ctx, app.BankKeeper, addr.Bytes(), sendCoins(evmSpendTestBalance)))
}

// TestSanctionBlocksEVMContractPayout runs contracts that pay out their own
// balance. A sanctioned contract's payout must fail when the EVM commits it,
// whoever calls the contract; the same code at a clean address pays out.
func TestSanctionBlocksEVMContractPayout(t *testing.T) {
	for name, code := range map[string][]byte{"call": payCallerByCall, "selfdestruct": payCallerBySuicide} {
		t.Run(name, func(t *testing.T) {
			app, ctx, _, addOnly := sanctionAppCtx(t)
			evmParams := evmtypes.DefaultParams()
			evmParams.EvmDenom = FeeDenom
			evmParams.ExtendedDenomOptions = &evmtypes.ExtendedDenomOptions{ExtendedDenom: FeeDenom}
			require.NoError(t, app.EVMKeeper.SetParams(ctx, evmParams))

			caller := common.HexToAddress("0xca11e7000000000000000000000000000000ca11")
			sanctioned := common.HexToAddress("0x5a7c000000000000000000000000000000005a7c")
			clean := common.HexToAddress("0xc1ea000000000000000000000000000000c1ea00")
			deployPayer(t, app, ctx, sanctioned, code)
			deployPayer(t, app, ctx, clean, code)

			msg := sanctiontypes.NewMsgSanctionAddresses(addOnly, []string{sdk.AccAddress(sanctioned.Bytes()).String()}, "rule drain-v1")
			_, err := app.MsgServiceRouter().Handler(msg)(ctx, msg)
			require.NoError(t, err)

			balance := func(ctx sdk.Context, addr common.Address) sdkmath.Int {
				return app.BankKeeper.GetBalance(ctx, addr.Bytes(), FeeDenom).Amount
			}

			cacheCtx, _ := ctx.CacheContext()
			err = callContract(t, app, cacheCtx, caller, sanctioned)
			require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)
			require.Equal(t, sdkmath.NewInt(evmSpendTestBalance), balance(cacheCtx, sanctioned))
			require.True(t, balance(cacheCtx, caller).IsZero())

			require.NoError(t, callContract(t, app, ctx, caller, clean))
			require.True(t, balance(ctx, clean).IsZero())
			require.Equal(t, sdkmath.NewInt(evmSpendTestBalance), balance(ctx, caller))
		})
	}
}

// TestEVMBankKeeperChargesNoGas checks the wrapper the EVM keeper writes
// balances through costs the same gas as the plain bank keeper, whether or
// not the account is sanctioned.
func TestEVMBankKeeperChargesNoGas(t *testing.T) {
	app, ctx, sanctioned, clean := sanctionSendCtx(t)
	wrapped := sanctionkeeper.NewEVMBankKeeper(*app.BankKeeper, &app.SanctionKeeper)

	gasOf := func(set func(sdk.Context) error) storetypes.Gas {
		gasCtx, _ := ctx.CacheContext()
		gasCtx = gasCtx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
		require.NoError(t, set(gasCtx))
		return gasCtx.GasMeter().GasConsumed()
	}
	for _, tc := range []struct {
		name string
		addr sdk.AccAddress
		amt  int64
	}{
		{"clean account lowered", clean, 400},
		{"clean account raised", clean, 1500},
		{"sanctioned account raised", sanctioned, 1500},
	} {
		coin := sdk.NewInt64Coin(FeeDenom, tc.amt)
		want := gasOf(func(c sdk.Context) error { return app.BankKeeper.UncheckedSetBalance(c, tc.addr, coin) })
		got := gasOf(func(c sdk.Context) error { return wrapped.UncheckedSetBalance(c, tc.addr, coin) })
		require.Equal(t, want, got, tc.name)
	}

	// Lowering a sanctioned account's balance to zero, which removes the
	// balance entry, is refused like any other decrease.
	err := wrapped.UncheckedSetBalance(ctx, sanctioned, sdk.NewInt64Coin(FeeDenom, 0))
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)
	require.Equal(t, sdkmath.NewInt(1000), app.BankKeeper.GetBalance(ctx, sanctioned, FeeDenom).Amount)
}

// TestSanctionSendRestrictionChargesNoGas checks the blacklist lookup adds no
// gas to a transfer, whether or not the sender is listed.
func TestSanctionSendRestrictionChargesNoGas(t *testing.T) {
	app, ctx, sanctioned, clean := sanctionSendCtx(t)
	to := sdk.MustAccAddressFromBech32(sanctionTestAddr(3))

	gasCtx := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
	_, err := app.SanctionKeeper.SendRestrictionFn(gasCtx, clean, to, sendCoins(1))
	require.NoError(t, err)
	_, err = app.SanctionKeeper.SendRestrictionFn(gasCtx, sanctioned, to, sendCoins(1))
	require.ErrorIs(t, err, sanctiontypes.ErrAccountBlacklisted)
	require.Zero(t, gasCtx.GasMeter().GasConsumed())
}
