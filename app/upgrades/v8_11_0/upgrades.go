package v8_11_0

import (
	"context"

	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// CreateUpgradeHandler runs the module migrations of cosmos-sdk v0.54 and
// ibc-go v11: x/auth 5 to 6 (pseudorandom account numbers), x/feegrant 2 to 3
// (expiry queue values) and ratelimit 1 to 2 (ibc-go's module replaces
// ibc-apps'). No store is added or removed.
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	_ *upgrades.UpgradeKeepers,
	_ map[string]*storetypes.KVStoreKey,
) upgradetypes.UpgradeHandler {
	return func(c context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ctx := sdk.UnwrapSDKContext(c)
		ctx.Logger().Info("Starting " + UpgradeName + " upgrade...")

		vm, err := mm.RunMigrations(ctx, configurator, vm)
		if err != nil {
			return vm, err
		}

		ctx.Logger().Info("Upgrade " + UpgradeName + " complete")
		return vm, nil
	}
}
