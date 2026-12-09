package app

import (
	"testing"

	v8_11_0 "github.com/MANTRA-Chain/mantrachain/v8/app/upgrades/v8_11_0"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	providertypes "github.com/cosmos/interchain-security/v7/x/ccv/provider/types"
	"github.com/stretchr/testify/require"
)

// TestProviderRemoval checks what the app keeps of the removed interchain
// security provider, and what the v8.11.0 upgrade cleans up.
func TestProviderRemoval(t *testing.T) {
	app := SetupWithEmptyStore(t)
	ctx := app.NewNextBlockContext(cmtproto.Header{Height: 1})

	_, err := app.InterfaceRegistry().Resolve(sdk.MsgTypeURL(&providertypes.MsgUpdateParams{}))
	require.NoError(t, err)

	pool := authtypes.NewModuleAddress(providertypes.ConsumerRewardsPool)
	require.Equal(t, "mantra1ap0mh6xzfn8943urr84q6ae7zfnar48aspn85h", pool.String()) // as on mainnet
	require.True(t, BlockedAddresses()[pool.String()])

	// the provider leaves a version map entry and a reward transfer in its pool
	versions := app.ModuleManager.GetVersionMap()
	versions[providertypes.ModuleName] = 1
	require.NoError(t, app.UpgradeKeeper.SetModuleVersionMap(ctx, versions))
	require.NoError(t, app.BankKeeper.SetParams(ctx, banktypes.DefaultParams()))
	require.NoError(t, app.DistrKeeper.FeePool.Set(ctx, distrtypes.InitialFeePool()))
	rewards := sdk.NewCoins(sdk.NewInt64Coin(FeeDenom, 1000))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, minttypes.ModuleName, rewards))
	require.NoError(t, app.BankKeeper.SendCoins(ctx, authtypes.NewModuleAddress(minttypes.ModuleName), pool, rewards))

	require.NoError(t, app.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: v8_11_0.UpgradeName}))

	versions, err = app.UpgradeKeeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	require.NotContains(t, versions, providertypes.ModuleName)
	require.True(t, app.BankKeeper.GetAllBalances(ctx, pool).IsZero())
	feePool, err := app.DistrKeeper.FeePool.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.NewDecCoinsFromCoins(rewards...), feePool.CommunityPool)
}
