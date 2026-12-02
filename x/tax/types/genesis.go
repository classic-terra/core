package types

import "fmt"

// DefaultGenesis returns the default tax genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params: DefaultParams(),
	}
}

// Validate performs basic genesis state validation returning an error upon any
// failure.
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}

	if gs.DynamicBurnTaxState != nil {
		if gs.DynamicBurnTaxState.CurrentRate.IsNil() || gs.DynamicBurnTaxState.CurrentRate.IsNegative() {
			return fmt.Errorf("invalid dynamic burn tax current rate: %s", gs.DynamicBurnTaxState.CurrentRate)
		}
		if gs.DynamicBurnTaxState.VolumeEma.IsNil() || gs.DynamicBurnTaxState.VolumeEma.IsNegative() {
			return fmt.Errorf("invalid dynamic burn tax volume ema: %s", gs.DynamicBurnTaxState.VolumeEma)
		}
		if !gs.DynamicBurnTaxState.PreviousRate.IsNil() && gs.DynamicBurnTaxState.PreviousRate.IsNegative() {
			return fmt.Errorf("invalid dynamic burn tax previous rate: %s", gs.DynamicBurnTaxState.PreviousRate)
		}
	}

	return nil
}
