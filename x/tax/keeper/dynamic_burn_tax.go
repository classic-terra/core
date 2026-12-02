package keeper

import (
	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/tax/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// GetDynamicBurnTaxState returns the stored dynamic burn tax state. found is
// false if the dynamic burn tax is not enabled.
func (k Keeper) GetDynamicBurnTaxState(ctx sdk.Context) (state types.DynamicBurnTaxState, found bool) {
	bz := ctx.KVStore(k.storeKey).Get(types.DynamicBurnTaxStateKey)
	if bz == nil {
		return state, false
	}

	k.cdc.MustUnmarshal(bz, &state)
	if state.PreviousRate.IsNil() {
		state.PreviousRate = state.CurrentRate
	}
	return state, true
}

// SetDynamicBurnTaxState stores the dynamic burn tax state.
func (k Keeper) SetDynamicBurnTaxState(ctx sdk.Context, state types.DynamicBurnTaxState) {
	if state.PreviousRate.IsNil() {
		state.PreviousRate = state.CurrentRate
	}
	ctx.KVStore(k.storeKey).Set(types.DynamicBurnTaxStateKey, k.cdc.MustMarshal(&state))
}

// DeleteDynamicBurnTaxState removes the dynamic burn tax state.
func (k Keeper) DeleteDynamicBurnTaxState(ctx sdk.Context) {
	ctx.KVStore(k.storeKey).Delete(types.DynamicBurnTaxStateKey)
}

// InitDynamicBurnTaxState (re)starts the dynamic burn tax from the static
// burn tax rate (bounded to [min, max]) with the volume EMA at its target, so
// the rate does not jump when the dynamic burn tax gets enabled.
func (k Keeper) InitDynamicBurnTaxState(ctx sdk.Context, params types.Params) {
	rate := types.ClampBurnTaxRate(params, params.BurnTaxRate)
	k.SetDynamicBurnTaxState(ctx, types.DynamicBurnTaxState{
		CurrentRate:  rate,
		PreviousRate: rate,
		VolumeEma:    sdkmath.LegacyNewDecFromInt(params.TargetBlockVolume),
	})
}

// GetGraceBurnTaxRate returns the lowest burn tax rate a fee may have been
// computed with and still be accepted as covering the tax: the lower of the
// current and the previous update interval's rate. Equal to GetBurnTaxRate
// when the dynamic burn tax is disabled or the rate did not rise.
func (k Keeper) GetGraceBurnTaxRate(ctx sdk.Context) sdkmath.LegacyDec {
	params := k.GetParams(ctx)
	if !params.DynamicBurnTaxEnabled {
		return params.BurnTaxRate
	}

	state, found := k.GetDynamicBurnTaxState(ctx)
	if !found {
		return params.BurnTaxRate
	}

	return types.GraceBurnTaxRate(params, state)
}

// RecordBlockTaxProceeds adds the taxable volume behind taxes, which were
// levied at rate, to the volume of this block. The block volume is the input
// of the dynamic burn tax in EndBlock.
//
// The bookkeeping runs on an infinite gas meter so that it does not change the
// gas cost of taxed transactions.
func (k Keeper) RecordBlockTaxProceeds(ctx sdk.Context, taxes sdk.Coins, rate sdkmath.LegacyDec) {
	if taxes.IsZero() || rate.IsNil() || !rate.IsPositive() {
		return
	}

	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	if !k.GetParams(ctx).DynamicBurnTaxEnabled {
		return
	}

	volume := k.GetBlockVolume(ctx).Add(k.TaxProceedsToVolume(ctx, taxes, rate))
	ctx.KVStore(k.storeKey).Set(types.BlockVolumeKey, k.cdc.MustMarshal(&sdk.DecProto{Dec: volume}))
}

// GetBlockVolume returns the taxable volume (in uluna) recorded in this block.
func (k Keeper) GetBlockVolume(ctx sdk.Context) sdkmath.LegacyDec {
	bz := ctx.KVStore(k.storeKey).Get(types.BlockVolumeKey)
	if bz == nil {
		return sdkmath.LegacyZeroDec()
	}

	volume := sdk.DecProto{}
	k.cdc.MustUnmarshal(bz, &volume)
	return volume.Dec
}

func (k Keeper) clearBlockVolume(ctx sdk.Context) {
	store := ctx.KVStore(k.storeKey)
	if store.Has(types.BlockVolumeKey) {
		store.Delete(types.BlockVolumeKey)
	}
}

// TaxProceedsToVolume converts taxes collected at rate into the taxable volume
// they were levied on, valued in uluna. Denoms without an oracle exchange rate
// are ignored.
func (k Keeper) TaxProceedsToVolume(ctx sdk.Context, proceeds sdk.Coins, rate sdkmath.LegacyDec) sdkmath.LegacyDec {
	volume := sdkmath.LegacyZeroDec()
	if !rate.IsPositive() {
		return volume
	}

	for _, coin := range proceeds {
		amount := sdkmath.LegacyNewDecFromInt(coin.Amount)

		if coin.Denom != core.MicroLunaDenom {
			exchangeRate, err := k.oracleKeeper.GetLunaExchangeRate(ctx, coin.Denom)
			if err != nil || !exchangeRate.IsPositive() {
				continue
			}
			// exchange rate is the price of 1 uluna in coin.Denom
			amount = amount.Quo(exchangeRate)
		}

		volume = volume.Add(amount)
	}

	return volume.Quo(rate)
}

// UpdateDynamicBurnTaxRate is called in every EndBlock. It folds the taxable
// volume of this block into the volume EMA and, every RateUpdateInterval
// blocks, adjusts the burn tax rate that applies from the next block on.
func (k Keeper) UpdateDynamicBurnTaxRate(ctx sdk.Context) {
	blockVolume := k.GetBlockVolume(ctx)
	k.clearBlockVolume(ctx)

	params := k.GetParams(ctx)
	if !params.DynamicBurnTaxEnabled {
		return
	}

	state, found := k.GetDynamicBurnTaxState(ctx)
	if !found {
		k.InitDynamicBurnTaxState(ctx, params)
		state, _ = k.GetDynamicBurnTaxState(ctx)
	}

	state.VolumeEma = types.NextVolumeEMA(state.VolumeEma, blockVolume, params.VolumeEmaSmoothing)

	interval := params.RateUpdateInterval
	isUpdateBlock := interval > 0 && ctx.BlockHeight() > 0 && uint64(ctx.BlockHeight())%interval == 0
	if isUpdateBlock {
		state.PreviousRate = types.ClampBurnTaxRate(params, state.CurrentRate)
		state.CurrentRate = types.NextBurnTaxRate(params, state.CurrentRate, state.VolumeEma)
	}

	k.SetDynamicBurnTaxState(ctx, state)

	if isUpdateBlock {
		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeDynamicBurnTax,
				sdk.NewAttribute(types.AttributeKeyBurnTaxRate, state.CurrentRate.String()),
				sdk.NewAttribute(types.AttributeKeyBlockVolume, blockVolume.String()),
				sdk.NewAttribute(types.AttributeKeyVolumeEMA, state.VolumeEma.String()),
			),
		)
	}
}
