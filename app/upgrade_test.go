package app

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	v8_11_0 "github.com/MANTRA-Chain/mantrachain/v8/app/upgrades/v8_11_0"
	providertypes "github.com/MANTRA-Chain/mantrachain/v8/x/legacy/provider/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	host "github.com/cosmos/ibc-go/v11/modules/core/24-host"
	ibcexported "github.com/cosmos/ibc-go/v11/modules/core/exported"
	"github.com/stretchr/testify/require"

	tokenfactorykeeper "github.com/MANTRA-Chain/mantrachain/v8/x/tokenfactory/keeper"
	tokenfactorytypes "github.com/MANTRA-Chain/mantrachain/v8/x/tokenfactory/types"
)

// TestUpgrade checks what the app keeps of the removed interchain security
// provider, and what the v8.11.0 upgrade does.
func TestUpgrade(t *testing.T) {
	app := SetupWithEmptyStore(t)
	ctx := app.NewNextBlockContext(cmtproto.Header{Height: 1})

	_, err := app.InterfaceRegistry().Resolve(sdk.MsgTypeURL(&providertypes.MsgUpdateParams{}))
	require.NoError(t, err)

	pool := authtypes.NewModuleAddress(providertypes.ConsumerRewardsPool)
	require.Equal(t, "mantra1ap0mh6xzfn8943urr84q6ae7zfnar48aspn85h", pool.String()) // as on mainnet
	require.True(t, BlockedAddresses()[pool.String()])

	// the provider leaves a version map entry and a reward transfer in its
	// pool, and anyone could add a denom whose before-send hook fails
	versions := app.ModuleManager.GetVersionMap()
	versions[providertypes.ModuleName] = 1
	versions[v8_11_0.ParamsModuleName] = 1
	require.NoError(t, app.UpgradeKeeper.SetModuleVersionMap(ctx, versions))
	// as the staking migration leaves them
	staking := stakingtypes.DefaultParams()
	staking.BondDenom = FeeDenom
	staking.KeyRotationFee = sdk.NewCoin(FeeDenom, stakingtypes.DefaultKeyRotationFeeAmount)
	require.NoError(t, app.StakingKeeper.SetParams(ctx, staking))
	// the lfdt-ibc v11.2.1 candidates moved this key; v11.3.0 reads it in place
	ctx.KVStore(app.GetKey(ibcexported.StoreKey)).Set(host.NextSequenceSendKey("transfer", "channel-0"), sdk.Uint64ToBigEndian(7))
	require.NoError(t, app.BankKeeper.SetParams(ctx, banktypes.DefaultParams()))
	require.NoError(t, app.DistrKeeper.FeePool.Set(ctx, distrtypes.InitialFeePool()))
	rewards := sdk.NewCoins(sdk.NewInt64Coin(FeeDenom, 1000))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, minttypes.ModuleName, rewards))
	require.NoError(t, app.BankKeeper.SendCoins(ctx, authtypes.NewModuleAddress(minttypes.ModuleName), pool, rewards))
	hooked := sendHookedDenom(t, app, ctx, pool)

	require.NoError(t, app.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: v8_11_0.UpgradeName}))

	versions, err = app.UpgradeKeeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	require.NotContains(t, versions, providertypes.ModuleName)
	require.NotContains(t, versions, v8_11_0.ParamsModuleName)
	require.Equal(t, sdk.NewCoins(hooked), app.BankKeeper.GetAllBalances(ctx, pool))
	feePool, err := app.DistrKeeper.FeePool.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.NewDecCoinsFromCoins(rewards...), feePool.CommunityPool)

	seq, found := app.IBCKeeper.ChannelKeeper.GetNextSequenceSend(ctx, "transfer", "channel-0")
	require.True(t, found)
	require.Equal(t, uint64(7), seq)

	staking.KeyRotationFee.Amount = sdkmath.NewInt(1_000_000_000_000_000_000) // 1 MANTRA
	after, err := app.StakingKeeper.GetParams(ctx)
	require.NoError(t, err)
	require.Equal(t, staking, after)
}

// sendHookedDenom sends `to` a tokenfactory coin whose before-send hook is not
// a contract, so any later send of it fails.
func sendHookedDenom(t *testing.T, app *App, ctx sdk.Context, to sdk.AccAddress) sdk.Coin {
	t.Helper()
	creator := sdk.AccAddress("hook-denom-creator__")
	require.NoError(t, app.TokenFactoryKeeper.SetParams(ctx, tokenfactorytypes.Params{}))
	denom, err := app.TokenFactoryKeeper.CreateDenom(ctx, creator.String(), "hooked")
	require.NoError(t, err)
	coin := sdk.NewInt64Coin(denom, 1)
	server := tokenfactorykeeper.NewMsgServerImpl(app.TokenFactoryKeeper)
	_, err = server.Mint(ctx, tokenfactorytypes.NewMsgMint(creator.String(), coin))
	require.NoError(t, err)
	require.NoError(t, app.BankKeeper.SendCoins(ctx, creator, to, sdk.NewCoins(coin)))
	_, err = server.SetBeforeSendHook(ctx, tokenfactorytypes.NewMsgSetBeforeSendHook(creator.String(), denom, creator.String()))
	require.NoError(t, err)
	require.Error(t, app.BankKeeper.SendCoins(ctx, to, creator, sdk.NewCoins(coin)))
	return coin
}
