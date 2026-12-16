package types

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// We don't want to charge users for denom creation
var (
	DefaultDenomCreationFee        sdk.Coins
	DefaultDenomCreationGasConsume uint64
	DefaultFeeCollectorAddress     = ""
)

func NewParams(denomCreationFee sdk.Coins, denomCreationGasConsume uint64, feeCollectorAddress string) Params {
	return Params{
		DenomCreationFee:        denomCreationFee,
		DenomCreationGasConsume: denomCreationGasConsume,
		FeeCollectorAddress:     feeCollectorAddress,
	}
}

// DefaultParams returns a default set of parameters
func DefaultParams() Params {
	return NewParams(DefaultDenomCreationFee, DefaultDenomCreationGasConsume, DefaultFeeCollectorAddress)
}

// Validate validates params
func (p Params) Validate() error {
	// DenomCreationFee and FeeCollectorAddress must be both set, or both unset
	hasDenomCreationFee := len(p.DenomCreationFee) > 0
	hasFeeCollectorAddress := p.FeeCollectorAddress != ""

	if hasDenomCreationFee != hasFeeCollectorAddress {
		return fmt.Errorf("DenomCreationFee and FeeCollectorAddr must be both set or both unset")
	}

	if err := validateDenomCreationFee(p.DenomCreationFee); err != nil {
		return fmt.Errorf("failed to validate DenomCreationFee: %w", err)
	}

	if err := validateFeeCollectorAddress(p.FeeCollectorAddress); err != nil {
		return fmt.Errorf("failed to validate FeeCollectorAddress: %w", err)
	}

	return nil
}

func validateDenomCreationFee(v sdk.Coins) error {
	if v.Validate() != nil {
		return fmt.Errorf("invalid denom creation fee: %+v", v)
	}

	return nil
}

func validateFeeCollectorAddress(v string) error {
	if len(v) == 0 {
		return nil
	}

	_, err := sdk.AccAddressFromBech32(v)
	if err != nil {
		return fmt.Errorf("invalid fee collector address: %w", err)
	}

	return nil
}
