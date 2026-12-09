package v8_11_0

import (
	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
)

const (
	// UpgradeName defines the on-chain upgrade name.
	UpgradeName = "v8.11.0"

	// ProviderModuleName is the removed provider's module name and store key,
	// copied from interchain-security so the app no longer imports it.
	ProviderModuleName = "provider"
)

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: storetypes.StoreUpgrades{
		Deleted: []string{ProviderModuleName},
	},
}
