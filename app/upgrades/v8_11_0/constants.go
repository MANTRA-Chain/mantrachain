package v8_11_0

import "github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"

// UpgradeName defines the on-chain upgrade name.
const UpgradeName = "v8.11.0"

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
}
