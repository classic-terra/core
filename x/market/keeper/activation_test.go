package keeper

import (
	"testing"

	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/market/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

// TestDelayedStart follows a chain from the upgrade to the end of its first epoch
func TestDelayedStart(t *testing.T) {
	input := CreateTestInput(t)
	k := input.MarketKeeper
	pool := sdk.NewCoins(
		sdk.NewInt64Coin(core.MicroLunaDenom, 10_000_000),
		sdk.NewInt64Coin(core.MicroUSDDenom, 10_000_000),
	)
	msgServer := setupSwapEnv(t, &input, pool)
	msg := types.NewMsgSwap(Addrs[0], sdk.NewInt64Coin(core.MicroLunaDenom, 1000), core.MicroUSDDenom)
	marketAddr := input.AccountKeeper.GetModuleAddress(types.ModuleName)

	start := int64(1000)
	end := start + int64(k.EpochLengthBlocks(input.Ctx))
	upgradeCtx := input.Ctx.WithBlockHeight(start)
	k.StartFirstEpoch(upgradeCtx)

	// Swaps are refused, and neither the upgrade block nor the rest of the epoch
	// touches the pool
	_, err := msgServer.Swap(upgradeCtx, msg)
	require.ErrorIs(t, err, types.ErrSwapsNotActive)
	_, err = msgServer.SwapSend(upgradeCtx, types.NewMsgSwapSend(Addrs[0], Addrs[1], msg.OfferCoin, msg.AskDenom))
	require.ErrorIs(t, err, types.ErrSwapsNotActive)
	collected := sdk.NewCoins(
		sdk.NewInt64Coin(core.MicroLunaDenom, 7_000_000),
		sdk.NewInt64Coin(core.MicroUSDDenom, 8_000_000),
	)
	require.NoError(t, FundModuleAccount(input, types.AccumulatorModuleName, collected))
	for _, h := range []int64{start, start + 1, end - 1} {
		k.ProcessEpochIfDue(input.Ctx.WithBlockHeight(h))
		require.True(t, k.IsActivationPending(input.Ctx))
		require.Equal(t, pool, input.BankKeeper.GetAllBalances(input.Ctx, marketAddr))
	}

	// Running the upgrade step again does not restart the epoch
	k.StartFirstEpoch(input.Ctx.WithBlockHeight(end - 1))
	require.Equal(t, start, k.GetLastEpochHeight(input.Ctx))

	// The epoch ends: the pool holds what was collected, and swaps work
	endCtx := input.Ctx.WithBlockHeight(end).WithEventManager(sdk.NewEventManager())
	k.ProcessEpochIfDue(endCtx)
	require.False(t, k.IsActivationPending(input.Ctx))
	require.Equal(t, collected, input.BankKeeper.GetAllBalances(input.Ctx, marketAddr))
	events := endCtx.EventManager().Events()
	require.Equal(t, types.EventActivation, events[len(events)-1].Type)
	_, err = msgServer.Swap(endCtx, msg)
	require.NoError(t, err)
}

// TestDelayedStartWaitsForBothSides checks that a one-sided pool does not enable swaps
func TestDelayedStartWaitsForBothSides(t *testing.T) {
	for _, denom := range []string{core.MicroLunaDenom, core.MicroUSDDenom} {
		t.Run(denom, func(t *testing.T) {
			input := CreateTestInput(t)
			k := input.MarketKeeper
			k.StartFirstEpoch(input.Ctx.WithBlockHeight(1))
			epoch := int64(k.EpochLengthBlocks(input.Ctx))

			require.NoError(t, FundModuleAccount(input, types.AccumulatorModuleName, sdk.NewCoins(
				sdk.NewInt64Coin(denom, 1000), sdk.NewInt64Coin(core.MicroKRWDenom, 1000),
			)))
			k.ProcessEpochIfDue(input.Ctx.WithBlockHeight(1 + epoch))
			require.True(t, k.IsActivationPending(input.Ctx))

			require.NoError(t, FundModuleAccount(input, types.AccumulatorModuleName, sdk.NewCoins(
				sdk.NewInt64Coin(core.MicroLunaDenom, 1000), sdk.NewInt64Coin(core.MicroUSDDenom, 1000),
			)))
			k.ProcessEpochIfDue(input.Ctx.WithBlockHeight(1 + 2*epoch))
			require.False(t, k.IsActivationPending(input.Ctx))
		})
	}
}
