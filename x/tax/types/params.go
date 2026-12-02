package types

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// DefaultGasPrices is set at runtime to the staking token with zero amount i.e. "0uatom"
// see DefaultZeroGlobalFee method in gaia/x/globalfee/ante/fee.go.
var DefaultGasPrices = sdk.NewDecCoins(
	sdk.NewDecCoinFromDec("uluna", sdkmath.LegacyNewDecWithPrec(28325, 3)),
	sdk.NewDecCoinFromDec("usdr", sdkmath.LegacyNewDecWithPrec(52469, 5)),
	sdk.NewDecCoinFromDec("uusd", sdkmath.LegacyNewDecWithPrec(75, 2)),
	sdk.NewDecCoinFromDec("ukrw", sdkmath.LegacyNewDecWithPrec(850, 0)),
	sdk.NewDecCoinFromDec("umnt", sdkmath.LegacyNewDecWithPrec(2142855, 3)),
	sdk.NewDecCoinFromDec("ueur", sdkmath.LegacyNewDecWithPrec(625, 3)),
	sdk.NewDecCoinFromDec("ucny", sdkmath.LegacyNewDecWithPrec(49, 1)),
	sdk.NewDecCoinFromDec("ujpy", sdkmath.LegacyNewDecWithPrec(8185, 2)),
	sdk.NewDecCoinFromDec("ugbp", sdkmath.LegacyNewDecWithPrec(55, 2)),
	sdk.NewDecCoinFromDec("uinr", sdkmath.LegacyNewDecWithPrec(544, 1)),
	sdk.NewDecCoinFromDec("ucad", sdkmath.LegacyNewDecWithPrec(95, 2)),
	sdk.NewDecCoinFromDec("uchf", sdkmath.LegacyNewDecWithPrec(7, 1)),
	sdk.NewDecCoinFromDec("uaud", sdkmath.LegacyNewDecWithPrec(95, 2)),
	sdk.NewDecCoinFromDec("usgd", sdkmath.LegacyNewDec(1)),
	sdk.NewDecCoinFromDec("uthb", sdkmath.LegacyNewDecWithPrec(231, 1)),
	sdk.NewDecCoinFromDec("usek", sdkmath.LegacyNewDecWithPrec(625, 2)),
	sdk.NewDecCoinFromDec("unok", sdkmath.LegacyNewDecWithPrec(625, 2)),
	sdk.NewDecCoinFromDec("udkk", sdkmath.LegacyNewDecWithPrec(45, 1)),
	sdk.NewDecCoinFromDec("uidr", sdkmath.LegacyNewDecWithPrec(10900, 0)),
	sdk.NewDecCoinFromDec("uphp", sdkmath.LegacyNewDecWithPrec(38, 0)),
	sdk.NewDecCoinFromDec("uhkd", sdkmath.LegacyNewDecWithPrec(585, 2)),
	sdk.NewDecCoinFromDec("umyr", sdkmath.LegacyNewDecWithPrec(3, 0)),
	sdk.NewDecCoinFromDec("utwd", sdkmath.LegacyNewDecWithPrec(20, 0)),
)

// Defaults of the dynamic burn tax. The dynamic burn tax is disabled by
// default and has to be enabled by governance.
var (
	// DefaultBurnTaxRateMin is the lower bound of the dynamic rate (0.5%).
	DefaultBurnTaxRateMin = sdkmath.LegacyNewDecWithPrec(5, 3)
	// DefaultBurnTaxRateMax is the upper bound of the dynamic rate (3%).
	DefaultBurnTaxRateMax = sdkmath.LegacyNewDecWithPrec(3, 2)
	// DefaultTargetBlockVolume is the taxable volume per block (in uluna) at
	// which the rate stays unchanged: 700k LUNC, roughly the mainnet average
	// derived from the epoch tax proceeds at 1.5% in December 2026.
	DefaultTargetBlockVolume = sdkmath.NewInt(700_000_000_000)
	// DefaultVolumeEmaSmoothing gives the volume EMA a time constant of about
	// 600 blocks (~1 hour).
	DefaultVolumeEmaSmoothing = sdkmath.LegacyNewDecWithPrec(1667, 6)
	// DefaultRateAdjustmentSpeed: a volume EMA 2x the target raises the rate
	// by 5% (relative) per update.
	DefaultRateAdjustmentSpeed = sdkmath.LegacyNewDecWithPrec(5, 2)
	// DefaultMaxRateChangePerUpdate caps the change to 5% (relative) per
	// update, i.e. at most ~34% per hour with the default interval.
	DefaultMaxRateChangePerUpdate = sdkmath.LegacyNewDecWithPrec(5, 2)
	// DefaultRateUpdateInterval updates the rate every 100 blocks (~10 min).
	DefaultRateUpdateInterval = uint64(100)
)

func NewParams() Params {
	return Params{}
}

// DefaultParams are the default tax2gas module parameters.
func DefaultParams() Params {
	return Params{
		GasPrices:   DefaultGasPrices,
		BurnTaxRate: sdkmath.LegacyNewDecWithPrec(5, 3),

		DynamicBurnTaxEnabled:  false,
		BurnTaxRateMin:         DefaultBurnTaxRateMin,
		BurnTaxRateMax:         DefaultBurnTaxRateMax,
		TargetBlockVolume:      DefaultTargetBlockVolume,
		VolumeEmaSmoothing:     DefaultVolumeEmaSmoothing,
		RateAdjustmentSpeed:    DefaultRateAdjustmentSpeed,
		MaxRateChangePerUpdate: DefaultMaxRateChangePerUpdate,
		RateUpdateInterval:     DefaultRateUpdateInterval,
	}
}

// WithDynamicBurnTaxDefaults returns a copy of the params where every unset
// dynamic burn tax field is filled with its default. Used by the store
// migration, since params stored before the dynamic burn tax existed decode
// with nil decimals for the new fields.
func (p Params) WithDynamicBurnTaxDefaults() Params {
	if p.BurnTaxRateMin.IsNil() {
		p.BurnTaxRateMin = DefaultBurnTaxRateMin
	}
	if p.BurnTaxRateMax.IsNil() {
		p.BurnTaxRateMax = DefaultBurnTaxRateMax
	}
	if p.TargetBlockVolume.IsNil() {
		p.TargetBlockVolume = DefaultTargetBlockVolume
	}
	if p.VolumeEmaSmoothing.IsNil() {
		p.VolumeEmaSmoothing = DefaultVolumeEmaSmoothing
	}
	if p.RateAdjustmentSpeed.IsNil() {
		p.RateAdjustmentSpeed = DefaultRateAdjustmentSpeed
	}
	if p.MaxRateChangePerUpdate.IsNil() {
		p.MaxRateChangePerUpdate = DefaultMaxRateChangePerUpdate
	}
	if p.RateUpdateInterval == 0 {
		p.RateUpdateInterval = DefaultRateUpdateInterval
	}
	return p
}

// Validate validates params.
func (p Params) Validate() error {
	/*if len(p.GasPrices) == 0 {
		return fmt.Errorf("must provide at least 1 gas prices")
	}*/
	// gas prices can be empty in case of 0 gas price

	if !p.BurnTaxRate.IsNil() && (p.BurnTaxRate.IsNegative() || p.BurnTaxRate.GT(sdkmath.LegacyOneDec())) {
		return fmt.Errorf("burn tax rate must be between 0 and 1: %s", p.BurnTaxRate)
	}

	if !p.DynamicBurnTaxEnabled {
		return nil
	}

	return p.validateDynamicBurnTax()
}

func (p Params) validateDynamicBurnTax() error {
	if p.BurnTaxRate.IsNil() || p.BurnTaxRateMin.IsNil() || p.BurnTaxRateMax.IsNil() ||
		p.TargetBlockVolume.IsNil() || p.VolumeEmaSmoothing.IsNil() ||
		p.RateAdjustmentSpeed.IsNil() || p.MaxRateChangePerUpdate.IsNil() {
		return fmt.Errorf("all dynamic burn tax params must be set when the dynamic burn tax is enabled")
	}

	// the rate is adjusted multiplicatively, a zero rate could never recover
	if !p.BurnTaxRateMin.IsPositive() {
		return fmt.Errorf("burn tax rate min must be positive: %s", p.BurnTaxRateMin)
	}
	if p.BurnTaxRateMax.LT(p.BurnTaxRateMin) {
		return fmt.Errorf("burn tax rate max (%s) must not be lower than min (%s)", p.BurnTaxRateMax, p.BurnTaxRateMin)
	}
	if p.BurnTaxRateMax.GT(sdkmath.LegacyOneDec()) {
		return fmt.Errorf("burn tax rate max must not exceed 1: %s", p.BurnTaxRateMax)
	}
	if !p.TargetBlockVolume.IsPositive() {
		return fmt.Errorf("target block volume must be positive: %s", p.TargetBlockVolume)
	}
	if !p.VolumeEmaSmoothing.IsPositive() || p.VolumeEmaSmoothing.GT(sdkmath.LegacyOneDec()) {
		return fmt.Errorf("volume ema smoothing must be in (0, 1]: %s", p.VolumeEmaSmoothing)
	}
	if p.RateAdjustmentSpeed.IsNegative() {
		return fmt.Errorf("rate adjustment speed must not be negative: %s", p.RateAdjustmentSpeed)
	}
	if p.MaxRateChangePerUpdate.IsNegative() || p.MaxRateChangePerUpdate.GTE(sdkmath.LegacyOneDec()) {
		return fmt.Errorf("max rate change per update must be in [0, 1): %s", p.MaxRateChangePerUpdate)
	}
	if p.RateUpdateInterval == 0 {
		return fmt.Errorf("rate update interval must be positive")
	}

	return nil
}
