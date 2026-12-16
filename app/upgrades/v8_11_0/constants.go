package v8_11_0

import (
	sdkmath "cosmossdk.io/math"
	"github.com/MANTRA-Chain/mantrachain/v8/app/upgrades"
	providertypes "github.com/MANTRA-Chain/mantrachain/v8/x/legacy/provider/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
)

const (
	// UpgradeName defines the on-chain upgrade name.
	UpgradeName = "v8.11.0"

	// ParamsModuleName is the name and store key of x/params, removed in
	// cosmos-sdk v0.55.
	ParamsModuleName = "params"
)

// KeyRotationFee is the fee, in the bond denom, for rotating a validator's
// consensus key: 1 MANTRA, where the sdk default is 10^-12 MANTRA.
var KeyRotationFee = sdkmath.NewIntWithDecimal(1, 18)

var Upgrade = upgrades.Upgrade{
	UpgradeName:          UpgradeName,
	CreateUpgradeHandler: CreateUpgradeHandler,
	StoreUpgrades: storetypes.StoreUpgrades{
		Deleted: []string{providertypes.StoreKey, ParamsModuleName},
	},
}
