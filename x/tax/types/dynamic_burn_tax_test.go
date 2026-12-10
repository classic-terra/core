package types_test

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/classic-terra/core/v4/x/tax/types"
	"github.com/stretchr/testify/require"
)

func dynamicParams() types.Params {
	p := types.DefaultParams()
	p.DynamicBurnTaxEnabled = true
	p.BurnTaxRate = sdkmath.LegacyNewDecWithPrec(15, 3) // 1.5%
	p.BurnTaxRateMin = sdkmath.LegacyNewDecWithPrec(5, 3)
	p.BurnTaxRateMax = sdkmath.LegacyNewDecWithPrec(3, 2)
	p.TargetBlockVolume = sdkmath.NewInt(1_000_000)
	p.VolumeEmaSmoothing = sdkmath.LegacyNewDecWithPrec(1, 1)
	p.RateAdjustmentSpeed = sdkmath.LegacyNewDecWithPrec(1, 2)
	p.MaxRateChangePerUpdate = sdkmath.LegacyNewDecWithPrec(5, 4)
	p.RateUpdateInterval = 100
	return p
}

func dec(s string) sdkmath.LegacyDec { return sdkmath.LegacyMustNewDecFromStr(s) }

func TestNextVolumeEMA(t *testing.T) {
	// ema + 0.1 * (2000 - 1000) = 1100
	require.Equal(t, dec("1100"), types.NextVolumeEMA(dec("1000"), dec("2000"), dec("0.1")))
	// ema + 0.1 * (0 - 1000) = 900
	require.Equal(t, dec("900"), types.NextVolumeEMA(dec("1000"), dec("0"), dec("0.1")))
	// smoothing 1 -> ema is the last block volume
	require.Equal(t, dec("42"), types.NextVolumeEMA(dec("1000"), dec("42"), dec("1")))
}

func TestNextBurnTaxRate(t *testing.T) {
	p := dynamicParams()
	rate := dec("0.015")

	t.Run("volume at target keeps the rate", func(t *testing.T) {
		require.Equal(t, rate, types.NextBurnTaxRate(p, rate, dec("1000000")))
	})

	t.Run("volume slightly above target raises the rate proportionally", func(t *testing.T) {
		// deviation 2% * speed 0.01 = 0.0002 relative
		require.Equal(t, dec("0.015003"), types.NextBurnTaxRate(p, rate, dec("1020000")))
	})

	t.Run("volume slightly below target lowers the rate proportionally", func(t *testing.T) {
		require.Equal(t, dec("0.014997"), types.NextBurnTaxRate(p, rate, dec("980000")))
	})

	t.Run("increase is capped per block", func(t *testing.T) {
		// 10x target -> 0.09 relative, capped at 0.0005
		require.Equal(t, dec("0.0150075"), types.NextBurnTaxRate(p, rate, dec("10000000")))
	})

	t.Run("decrease is capped per block", func(t *testing.T) {
		require.Equal(t, dec("0.0149925"), types.NextBurnTaxRate(p, rate, dec("0")))
	})

	t.Run("rate does not exceed max", func(t *testing.T) {
		require.Equal(t, p.BurnTaxRateMax, types.NextBurnTaxRate(p, p.BurnTaxRateMax, dec("10000000")))
	})

	t.Run("rate does not fall below min", func(t *testing.T) {
		require.Equal(t, p.BurnTaxRateMin, types.NextBurnTaxRate(p, p.BurnTaxRateMin, dec("0")))
	})

	t.Run("out of bounds rate is pulled into bounds", func(t *testing.T) {
		require.Equal(t, p.BurnTaxRateMax, types.NextBurnTaxRate(p, dec("0.5"), dec("1000000")))
	})

	t.Run("sustained high volume converges to max", func(t *testing.T) {
		r := rate
		for i := 0; i < 5000; i++ {
			r = types.NextBurnTaxRate(p, r, dec("5000000"))
		}
		require.Equal(t, p.BurnTaxRateMax, r)
	})
}

func TestParamsValidateDynamicBurnTax(t *testing.T) {
	require.NoError(t, types.DefaultParams().Validate())
	require.NoError(t, dynamicParams().Validate())

	// disabled with unset dynamic fields (params stored before the upgrade)
	legacy := types.Params{GasPrices: types.DefaultGasPrices, BurnTaxRate: dec("0.015")}
	require.NoError(t, legacy.Validate())

	// enabled with unset dynamic fields
	legacy.DynamicBurnTaxEnabled = true
	require.Error(t, legacy.Validate())
	require.NoError(t, legacy.WithDynamicBurnTaxDefaults().Validate())

	cases := map[string]func(p *types.Params){
		"burn tax rate above 1":  func(p *types.Params) { p.BurnTaxRate = dec("1.1") },
		"negative burn tax rate": func(p *types.Params) { p.BurnTaxRate = dec("-0.1") },
		"zero min":               func(p *types.Params) { p.BurnTaxRateMin = dec("0") },
		"max below min":          func(p *types.Params) { p.BurnTaxRateMax = dec("0.001") },
		"max above 1":            func(p *types.Params) { p.BurnTaxRateMax = dec("1.5") },
		"zero target":            func(p *types.Params) { p.TargetBlockVolume = sdkmath.ZeroInt() },
		"zero smoothing":         func(p *types.Params) { p.VolumeEmaSmoothing = dec("0") },
		"smoothing above 1":      func(p *types.Params) { p.VolumeEmaSmoothing = dec("1.1") },
		"negative speed":         func(p *types.Params) { p.RateAdjustmentSpeed = dec("-0.1") },
		"max change of 100%":     func(p *types.Params) { p.MaxRateChangePerUpdate = dec("1") },
		"negative max change":    func(p *types.Params) { p.MaxRateChangePerUpdate = dec("-0.1") },
		"zero update interval":   func(p *types.Params) { p.RateUpdateInterval = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := dynamicParams()
			mutate(&p)
			require.Error(t, p.Validate())
		})
	}
}

func TestWithDynamicBurnTaxDefaultsKeepsSetValues(t *testing.T) {
	p := dynamicParams()
	require.Equal(t, p, p.WithDynamicBurnTaxDefaults())
}

func TestGraceBurnTaxRate(t *testing.T) {
	p := dynamicParams()

	rising := types.DynamicBurnTaxState{CurrentRate: dec("0.016"), PreviousRate: dec("0.015")}
	require.Equal(t, dec("0.015"), types.GraceBurnTaxRate(p, rising))

	falling := types.DynamicBurnTaxState{CurrentRate: dec("0.014"), PreviousRate: dec("0.015")}
	require.Equal(t, dec("0.014"), types.GraceBurnTaxRate(p, falling))

	noPrevious := types.DynamicBurnTaxState{CurrentRate: dec("0.016")}
	require.Equal(t, dec("0.016"), types.GraceBurnTaxRate(p, noPrevious))

	// previous rate below the (new) min is bounded
	belowMin := types.DynamicBurnTaxState{CurrentRate: dec("0.016"), PreviousRate: dec("0.001")}
	require.Equal(t, p.BurnTaxRateMin, types.GraceBurnTaxRate(p, belowMin))
}
