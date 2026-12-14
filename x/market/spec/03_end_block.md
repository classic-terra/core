<!--
order: 3
-->

# End Block

## Replenish Pool
At each `EndBlock`, the value of `TerraPoolDelta` is decreased depending on `PoolRecoveryPeriod` of parameter.

This allows the network to sharply increase spread fees in during acute price fluctuations, and automatically return the spread to normal after some time when the price change is long term.

```go
func (k Keeper) ReplenishPools(ctx sdk.Context) {
	delta := k.GetTerraPoolDelta(ctx)
	regressionAmt := delta.QuoInt64(k.PoolRecoveryPeriod(ctx))

	// Replenish terra pool towards base pool
	// regressionAmt cannot make delta zero
	delta = delta.Sub(regressionAmt)

	k.SetTerraPoolDelta(ctx, delta)
}
```

## Epochs and delayed start
Every `EpochLengthBlocks`, the module burns what is left in the pool and refills it from the `market_accumulator` account.

The v15 upgrade starts the first epoch at the upgrade height and disables swaps (`ErrSwapsNotActive`). When that epoch ends, the pool is refilled with the taxes collected since the upgrade. Swaps are enabled if the pool then holds `uluna` and at least one denom it can be swapped with. Otherwise they stay disabled for another epoch. Coins that were in the market account before the upgrade are burned at the end of the first epoch.
