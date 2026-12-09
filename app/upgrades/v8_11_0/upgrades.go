package v8_11_0

import (
	"context"

	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	providertypes "github.com/cosmos/interchain-security/v7/x/ccv/provider/types"
)

// CreateUpgradeHandler runs the module migrations of cosmos-sdk v0.54 and
// ibc-go v11: x/auth 5 to 6 (pseudorandom account numbers), x/feegrant 2 to 3
// (expiry queue values) and ratelimit 1 to 2 (ibc-go's module replaces
// ibc-apps').
//
// It also removes the interchain security provider: the store loader deletes
// its store, and the handler its entry in the x/upgrade module version map,
// which RunMigrations leaves in place for modules no longer in the manager.
// A reward transfer the provider received in its last block is still in its
// pool, and goes to the community pool.
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	keepers *upgrades.UpgradeKeepers,
	storekeys map[string]*storetypes.KVStoreKey,
) upgradetypes.UpgradeHandler {
	return func(c context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ctx := sdk.UnwrapSDKContext(c)
		ctx.Logger().Info("Starting " + UpgradeName + " upgrade...")

		versions := prefix.NewStore(ctx.KVStore(storekeys[upgradetypes.StoreKey]), []byte{upgradetypes.VersionMapByte})
		versions.Delete([]byte(providertypes.ModuleName))

		pool := authtypes.NewModuleAddress(providertypes.ConsumerRewardsPool)
		if rewards := keepers.BankKeeper.GetAllBalances(ctx, pool); !rewards.IsZero() {
			if err := keepers.DistrKeeper.FundCommunityPool(ctx, rewards, pool); err != nil {
				return vm, err
			}
		}

		vm, err := mm.RunMigrations(ctx, configurator, vm)
		if err != nil {
			return vm, err
		}

		ctx.Logger().Info("Upgrade " + UpgradeName + " complete")
		return vm, nil
	}
}
