package v8_11_0

import (
	"context"

	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	providertypes "github.com/MANTRA-Chain/mantrachain/v8/x/legacy/provider/types"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// CreateUpgradeHandler runs the module migrations of cosmos-sdk v0.54 and
// v0.55 and ibc-go v11: x/auth 5 to 7 (pseudorandom account numbers, then the
// ML-DSA-65 signature cost), x/staking 5 to 6 (key rotation fee), x/feegrant
// 2 to 3 (expiry queue values) and ratelimit 1 to 2 (ibc-go's module replaces
// ibc-apps'), then sets the key rotation fee to KeyRotationFee.
//
// It also removes x/params and the interchain security provider: the store loader deletes their stores, and the handler
// their entries in the x/upgrade module version map, which RunMigrations
// leaves in place for modules no longer in the manager.
// A reward transfer the provider received in its last block is still in its
// pool, and goes to the community pool one denom at a time: anyone could send
// the pool a tokenfactory denom whose before-send hook fails, and that denom
// is left behind rather than failing the upgrade.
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
		versions.Delete([]byte(ParamsModuleName))

		pool := authtypes.NewModuleAddress(providertypes.ConsumerRewardsPool)
		for _, coin := range keepers.BankKeeper.GetAllBalances(ctx, pool) {
			cacheCtx, write := ctx.CacheContext()
			if err := keepers.DistrKeeper.FundCommunityPool(cacheCtx, sdk.NewCoins(coin), pool); err != nil {
				ctx.Logger().Error("left in the provider's reward pool", "coin", coin, "err", err)
				continue
			}
			write()
		}

		vm, err := mm.RunMigrations(ctx, configurator, vm)
		if err != nil {
			return vm, err
		}

		staking, err := keepers.StakingKeeper.GetParams(ctx)
		if err != nil {
			return vm, err
		}
		staking.KeyRotationFee = sdk.NewCoin(staking.BondDenom, KeyRotationFee)
		if err := keepers.StakingKeeper.SetParams(ctx, staking); err != nil {
			return vm, err
		}

		ctx.Logger().Info("Upgrade " + UpgradeName + " complete")
		return vm, nil
	}
}
