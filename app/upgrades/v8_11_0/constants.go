package v8_11_0

import (
	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	providertypes "github.com/cosmos/interchain-security/v7/x/ccv/provider/types"
)

// UpgradeName defines the on-chain upgrade name.
const UpgradeName = "v8.11.0"

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: storetypes.StoreUpgrades{
		Deleted: []string{providertypes.StoreKey},
	},
}
