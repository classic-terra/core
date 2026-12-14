package keeper

import (
	"fmt"

	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/market/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// IsActivationPending reports whether swaps are still disabled because the first epoch
// after the upgrade has not been collected yet.
func (k Keeper) IsActivationPending(ctx sdk.Context) bool {
	return ctx.KVStore(k.storeKey).Has(types.ActivationPendingKey)
}

// SetActivationPending disables swaps until the first funded epoch, or enables them
func (k Keeper) SetActivationPending(ctx sdk.Context, pending bool) {
	store := ctx.KVStore(k.storeKey)
	if pending {
		store.Set(types.ActivationPendingKey, []byte{1})
	} else {
		store.Delete(types.ActivationPendingKey)
	}
}

// StartFirstEpoch is called by the upgrade that introduces the swap pool. It starts a
// full collection epoch at the current height and keeps swaps disabled until that epoch
// ends with a funded pool. It does nothing if epochs are already running.
func (k Keeper) StartFirstEpoch(ctx sdk.Context) {
	if k.GetLastEpochHeight(ctx) != 0 {
		return
	}
	k.SetLastEpochHeight(ctx, ctx.BlockHeight())
	k.SetActivationPending(ctx, true)
}

// activateIfFunded enables swaps once the refilled pool holds uluna and at least one
// denom it can be swapped with. Otherwise swaps stay disabled for another epoch.
func (k Keeper) activateIfFunded(ctx sdk.Context, poolBalances sdk.Coins) {
	if !k.IsActivationPending(ctx) || !poolBalances.AmountOf(core.MicroLunaDenom).IsPositive() {
		return
	}

	for _, coin := range poolBalances {
		if !k.isAllowedSwapDenom(coin.Denom) {
			continue
		}
		k.SetActivationPending(ctx, false)
		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventActivation,
				sdk.NewAttribute(sdk.AttributeKeyModule, types.ModuleName),
				sdk.NewAttribute(types.AttributeKeyHeight, fmt.Sprintf("%d", ctx.BlockHeight())),
			),
		)
		return
	}
}
