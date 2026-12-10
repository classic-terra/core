package types

import (
	sdkmath "cosmossdk.io/math"
)

// NextVolumeEMA returns the exponential moving average of the taxable volume
// per block after observing blockVolume:
//
//	ema' = ema + smoothing * (blockVolume - ema)
func NextVolumeEMA(ema, blockVolume, smoothing sdkmath.LegacyDec) sdkmath.LegacyDec {
	return ema.Add(smoothing.Mul(blockVolume.Sub(ema)))
}

// NextBurnTaxRate returns the burn tax rate for the next update interval. The rate moves
// in the direction of the volume: above target it rises, below target it
// falls, proportional to the relative deviation of the volume EMA from the
// target:
//
//	change = clamp(speed * (ema - target) / target, -maxChange, +maxChange)
//	rate'  = clamp(rate * (1 + change), rateMin, rateMax)
func NextBurnTaxRate(params Params, rate, volumeEMA sdkmath.LegacyDec) sdkmath.LegacyDec {
	target := sdkmath.LegacyNewDecFromInt(params.TargetBlockVolume)

	change := params.RateAdjustmentSpeed.Mul(volumeEMA.Sub(target)).Quo(target)

	maxChange := params.MaxRateChangePerUpdate
	if change.GT(maxChange) {
		change = maxChange
	} else if change.LT(maxChange.Neg()) {
		change = maxChange.Neg()
	}

	return ClampBurnTaxRate(params, rate.Mul(sdkmath.LegacyOneDec().Add(change)))
}

// ClampBurnTaxRate bounds rate to [BurnTaxRateMin, BurnTaxRateMax].
func ClampBurnTaxRate(params Params, rate sdkmath.LegacyDec) sdkmath.LegacyDec {
	if rate.LT(params.BurnTaxRateMin) {
		return params.BurnTaxRateMin
	}
	if rate.GT(params.BurnTaxRateMax) {
		return params.BurnTaxRateMax
	}
	return rate
}

// GraceBurnTaxRate returns the lower of the current and the previous rate.
// A fee computed with the rate of the previous update interval covers the tax
// at this rate.
func GraceBurnTaxRate(params Params, state DynamicBurnTaxState) sdkmath.LegacyDec {
	current := ClampBurnTaxRate(params, state.CurrentRate)
	if state.PreviousRate.IsNil() {
		return current
	}

	previous := ClampBurnTaxRate(params, state.PreviousRate)
	if previous.LT(current) {
		return previous
	}
	return current
}
