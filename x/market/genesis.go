package market

import (
	"fmt"

	"github.com/classic-terra/core/v4/x/market/keeper"
	"github.com/classic-terra/core/v4/x/market/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// InitGenesis initialize default parameters
// and the keeper's address to pubkey map
func InitGenesis(ctx sdk.Context, keeper keeper.Keeper, data *types.GenesisState) {
	keeper.SetParams(ctx, data.Params)
	keeper.SetTerraPoolDelta(ctx, data.TerraPoolDelta)

	if data.LastEpochHeight > 0 {
		// An export for height zero restarts block heights, which would leave the epoch
		// start in the future. Start a new full epoch in that case.
		keeper.SetLastEpochHeight(ctx, min(data.LastEpochHeight, max(ctx.BlockHeight(), 1)))
	}
	keeper.SetActivationPending(ctx, data.ActivationPending)

	// check if the module account exists
	moduleAcc := keeper.GetMarketAccount(ctx)
	if moduleAcc == nil {
		panic(fmt.Sprintf("%s module account has not been set", types.ModuleName))
	}
	keeper.EnsureMarketAccumulatorAccount(ctx)
}

// ExportGenesis writes the current store values
// to a genesis file, which can be imported again
// with InitGenesis. TWAP history, the last tally time and the daily cap counters are
// not exported: swaps stay closed until the oracle has rebuilt the price history, and
// the daily cap restarts from the pool balance.
func ExportGenesis(ctx sdk.Context, keeper keeper.Keeper) (data *types.GenesisState) {
	params := keeper.GetParams(ctx)
	terraPoolDelta := keeper.GetTerraPoolDelta(ctx)

	data = types.NewGenesisState(terraPoolDelta, params)
	data.LastEpochHeight = keeper.GetLastEpochHeight(ctx)
	data.ActivationPending = keeper.IsActivationPending(ctx)
	return data
}
