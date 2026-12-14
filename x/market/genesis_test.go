package market

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/classic-terra/core/v4/x/market/keeper"
	"github.com/classic-terra/core/v4/x/market/types"
	"github.com/stretchr/testify/require"
)

func TestExportInitGenesis(t *testing.T) {
	input := keeper.CreateTestInput(t)
	input.MarketKeeper.SetTerraPoolDelta(input.Ctx, sdkmath.LegacyNewDec(1123))
	genesis := ExportGenesis(input.Ctx, input.MarketKeeper)

	newInput := keeper.CreateTestInput(t)
	InitGenesis(newInput.Ctx, newInput.MarketKeeper, genesis)
	newGenesis := ExportGenesis(newInput.Ctx, newInput.MarketKeeper)

	require.Equal(t, genesis, newGenesis)
}

func TestExportInitGenesisEpochState(t *testing.T) {
	input := keeper.CreateTestInput(t)
	input.MarketKeeper.StartFirstEpoch(input.Ctx.WithBlockHeight(1000))
	genesis := ExportGenesis(input.Ctx, input.MarketKeeper)
	require.NoError(t, types.ValidateGenesis(genesis))
	require.Equal(t, int64(1000), genesis.LastEpochHeight)
	require.True(t, genesis.ActivationPending)

	for _, tc := range []struct{ height, want int64 }{
		{height: 2000, want: 1000}, // chain continues at its height
		{height: 0, want: 1},       // heights restart: a new full epoch begins
	} {
		newInput := keeper.CreateTestInput(t)
		InitGenesis(newInput.Ctx.WithBlockHeight(tc.height), newInput.MarketKeeper, genesis)
		require.Equal(t, tc.want, newInput.MarketKeeper.GetLastEpochHeight(newInput.Ctx))
		require.True(t, newInput.MarketKeeper.IsActivationPending(newInput.Ctx))
	}
}
