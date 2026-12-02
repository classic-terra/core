package keeper_test

import (
	"fmt"
	"testing"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/tax/keeper"
	"github.com/classic-terra/core/v4/x/tax/types"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	distributionKeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"

	treasurykeeper "github.com/classic-terra/core/v4/x/treasury/keeper"
)

type fakeOracle map[string]sdkmath.LegacyDec

func (f fakeOracle) GetLunaExchangeRate(_ sdk.Context, denom string) (sdkmath.LegacyDec, error) {
	if denom == core.MicroLunaDenom {
		return sdkmath.LegacyOneDec(), nil
	}
	if r, ok := f[denom]; ok {
		return r, nil
	}
	return sdkmath.LegacyZeroDec(), fmt.Errorf("unknown denom %s", denom)
}

func setupKeeper(t *testing.T) (keeper.Keeper, sdk.Context) {
	t.Helper()
	k, ctx, _ := setupKeeperWithKey(t)
	return k, ctx
}

func setupKeeperWithKey(t *testing.T) (keeper.Keeper, sdk.Context, *storetypes.KVStoreKey) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testutil.DefaultContextWithDB(t, key, storetypes.NewTransientStoreKey("transient_test")).Ctx.WithBlockHeight(1)
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())

	k := keeper.NewKeeper(
		cdc, key,
		bankkeeper.BaseKeeper{}, treasurykeeper.Keeper{}, distributionKeeper.Keeper{},
		fakeOracle{"ukrw": sdkmath.LegacyNewDec(10)}, // 1 uluna = 10 ukrw
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
	)
	require.NoError(t, k.SetParams(ctx, types.DefaultParams()))
	return k, ctx, key
}

// legacyParamsBytes encodes params the way they were stored before the
// dynamic burn tax existed: only fields 1 (gas_prices) and 2 (burn_tax_rate).
func legacyParamsBytes(t *testing.T, p types.Params) []byte {
	t.Helper()
	full, err := p.Marshal()
	require.NoError(t, err)

	var out []byte
	for len(full) > 0 {
		num, typ, n := protowire.ConsumeTag(full)
		require.GreaterOrEqual(t, n, 0)
		m := protowire.ConsumeFieldValue(num, typ, full[n:])
		require.GreaterOrEqual(t, m, 0)
		if num <= 2 {
			out = append(out, full[:n+m]...)
		}
		full = full[n+m:]
	}
	return out
}

func testDynamicParams() types.Params {
	p := types.DefaultParams()
	p.DynamicBurnTaxEnabled = true
	p.BurnTaxRate = sdkmath.LegacyNewDecWithPrec(1, 2) // 1%
	p.TargetBlockVolume = sdkmath.NewInt(1_000_000)
	p.VolumeEmaSmoothing = sdkmath.LegacyOneDec() // ema = last block, easy to assert
	p.RateUpdateInterval = 1                      // update every block, easy to assert
	return p
}

func enableDynamic(t *testing.T, k keeper.Keeper, ctx sdk.Context, p types.Params) {
	t.Helper()
	_, err := keeper.NewMsgServerImpl(k).UpdateParams(ctx, &types.MsgUpdateParams{Authority: k.GetAuthority(), Params: p})
	require.NoError(t, err)
}

func TestBurnTaxRateStaticWhenDisabled(t *testing.T) {
	k, ctx := setupKeeper(t)
	require.Equal(t, types.DefaultParams().BurnTaxRate, k.GetBurnTaxRate(ctx))

	_, found := k.GetDynamicBurnTaxState(ctx)
	require.False(t, found)

	// EndBlock is a no-op
	k.UpdateDynamicBurnTaxRate(ctx)
	require.Equal(t, types.DefaultParams().BurnTaxRate, k.GetBurnTaxRate(ctx))

	// taxes are not recorded
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 100)), sdkmath.LegacyNewDecWithPrec(1, 2))
	require.True(t, k.GetBlockVolume(ctx).IsZero())
	require.Equal(t, types.DefaultParams().BurnTaxRate, k.GetGraceBurnTaxRate(ctx))
}

func TestEnableAndDisableViaGovernance(t *testing.T) {
	k, ctx := setupKeeper(t)
	p := testDynamicParams()
	enableDynamic(t, k, ctx, p)

	state, found := k.GetDynamicBurnTaxState(ctx)
	require.True(t, found)
	require.Equal(t, p.BurnTaxRate, state.CurrentRate)
	require.Equal(t, p.BurnTaxRate, state.PreviousRate)
	require.Equal(t, sdkmath.LegacyNewDecFromInt(p.TargetBlockVolume), state.VolumeEma)
	require.Equal(t, p.BurnTaxRate, k.GetBurnTaxRate(ctx))

	res, err := k.DynamicBurnTax(ctx, &types.QueryDynamicBurnTaxRequest{})
	require.NoError(t, err)
	require.True(t, res.Enabled)
	require.Equal(t, state, *res.State)

	// changing other params while enabled keeps the running rate
	k.SetDynamicBurnTaxState(ctx, types.DynamicBurnTaxState{CurrentRate: sdkmath.LegacyNewDecWithPrec(2, 2), PreviousRate: sdkmath.LegacyNewDecWithPrec(2, 2), VolumeEma: sdkmath.LegacyOneDec()})
	p.TargetBlockVolume = sdkmath.NewInt(5_000_000)
	enableDynamic(t, k, ctx, p)
	require.Equal(t, sdkmath.LegacyNewDecWithPrec(2, 2), k.GetBurnTaxRate(ctx))

	// disabling falls back to the static rate
	p.DynamicBurnTaxEnabled = false
	enableDynamic(t, k, ctx, p)
	_, found = k.GetDynamicBurnTaxState(ctx)
	require.False(t, found)
	require.Equal(t, p.BurnTaxRate, k.GetBurnTaxRate(ctx))

	res, err = k.DynamicBurnTax(ctx, &types.QueryDynamicBurnTaxRequest{})
	require.NoError(t, err)
	require.False(t, res.Enabled)
	require.Nil(t, res.State)
}

func TestEnableRejectsInvalidParams(t *testing.T) {
	k, ctx := setupKeeper(t)
	p := testDynamicParams()
	p.BurnTaxRateMin = sdkmath.LegacyZeroDec()

	_, err := keeper.NewMsgServerImpl(k).UpdateParams(ctx, &types.MsgUpdateParams{Authority: k.GetAuthority(), Params: p})
	require.Error(t, err)
	_, found := k.GetDynamicBurnTaxState(ctx)
	require.False(t, found)
}

func TestHighVolumeRaisesRate(t *testing.T) {
	k, ctx := setupKeeper(t)
	p := testDynamicParams()
	enableDynamic(t, k, ctx, p)

	// 1% of 3,000,000 uluna volume = 30,000 uluna tax (3x target)
	rate := sdkmath.LegacyNewDecWithPrec(1, 2)
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 20_000)), rate)
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 10_000)), rate)
	require.Equal(t, sdkmath.LegacyNewDec(3_000_000), k.GetBlockVolume(ctx))

	k.UpdateDynamicBurnTaxRate(ctx)

	state, _ := k.GetDynamicBurnTaxState(ctx)
	require.Equal(t, sdkmath.LegacyNewDec(3_000_000), state.VolumeEma)
	// capped at +5%: 0.01 * 1.05
	require.Equal(t, sdkmath.LegacyMustNewDecFromStr("0.0105"), state.CurrentRate)
	require.Equal(t, rate, state.PreviousRate)
	require.Equal(t, state.CurrentRate, k.GetBurnTaxRate(ctx))
	// fees computed at the previous rate are still accepted
	require.Equal(t, rate, k.GetGraceBurnTaxRate(ctx))
	require.True(t, k.GetBlockVolume(ctx).IsZero(), "block volume reset in EndBlock")
}

func TestNoVolumeLowersRate(t *testing.T) {
	k, ctx := setupKeeper(t)
	enableDynamic(t, k, ctx, testDynamicParams())

	k.UpdateDynamicBurnTaxRate(ctx)

	state, _ := k.GetDynamicBurnTaxState(ctx)
	require.True(t, state.VolumeEma.IsZero())
	require.Equal(t, sdkmath.LegacyMustNewDecFromStr("0.0095"), state.CurrentRate)
	// falling rate: no grace needed, the lower current rate applies
	require.Equal(t, state.CurrentRate, k.GetGraceBurnTaxRate(ctx))
}

func TestVolumeOfOtherDenomsValuedInLuna(t *testing.T) {
	k, ctx := setupKeeper(t)
	enableDynamic(t, k, ctx, testDynamicParams())

	// 10,000 ukrw tax = 1,000 uluna = 100,000 uluna volume at 1%;
	// denoms without exchange rate are ignored
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(
		sdk.NewInt64Coin("ukrw", 10_000),
		sdk.NewInt64Coin("unknown", 99_999),
		sdk.NewInt64Coin(core.MicroLunaDenom, 1_000),
	), sdkmath.LegacyNewDecWithPrec(1, 2))
	k.UpdateDynamicBurnTaxRate(ctx)

	state, _ := k.GetDynamicBurnTaxState(ctx)
	require.Equal(t, sdkmath.LegacyNewDec(200_000), state.VolumeEma)
}

func TestRecordBlockTaxProceedsConsumesNoGas(t *testing.T) {
	k, ctx := setupKeeper(t)
	enableDynamic(t, k, ctx, testDynamicParams())

	gasMeter := storetypes.NewGasMeter(1_000_000)
	ctx = ctx.WithGasMeter(gasMeter)
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 1_000)), sdkmath.LegacyNewDecWithPrec(1, 2))
	require.Zero(t, gasMeter.GasConsumed())
}

func TestGenesisRoundTrip(t *testing.T) {
	k, ctx := setupKeeper(t)
	enableDynamic(t, k, ctx, testDynamicParams())
	k.SetDynamicBurnTaxState(ctx, types.DynamicBurnTaxState{
		CurrentRate:  sdkmath.LegacyMustNewDecFromStr("0.0123"),
		PreviousRate: sdkmath.LegacyMustNewDecFromStr("0.0111"),
		VolumeEma:    sdkmath.LegacyNewDec(777),
	})

	exported := k.ExportGenesis(ctx)
	require.NotNil(t, exported.DynamicBurnTaxState)
	require.NoError(t, exported.Validate())

	k2, ctx2 := setupKeeper(t)
	k2.InitGenesis(ctx2, exported)
	require.Equal(t, sdkmath.LegacyMustNewDecFromStr("0.0123"), k2.GetBurnTaxRate(ctx2))
	state, _ := k2.GetDynamicBurnTaxState(ctx2)
	require.Equal(t, sdkmath.LegacyNewDec(777), state.VolumeEma)
	require.Equal(t, sdkmath.LegacyMustNewDecFromStr("0.0111"), state.PreviousRate)

	// default genesis: disabled, no state
	k3, ctx3 := setupKeeper(t)
	k3.InitGenesis(ctx3, types.DefaultGenesisState())
	require.Nil(t, k3.ExportGenesis(ctx3).DynamicBurnTaxState)
}

func TestMigrate2to3(t *testing.T) {
	k, ctx, key := setupKeeperWithKey(t)

	// params as stored before the upgrade: no dynamic burn tax fields
	legacy := types.Params{GasPrices: types.DefaultGasPrices, BurnTaxRate: sdkmath.LegacyNewDecWithPrec(15, 3)}
	ctx.KVStore(key).Set(types.ParamsKey, legacyParamsBytes(t, legacy))
	require.True(t, k.GetParams(ctx).BurnTaxRateMin.IsNil())
	// before the migration the static rate keeps working
	require.Equal(t, legacy.BurnTaxRate, k.GetBurnTaxRate(ctx))

	require.NoError(t, keeper.NewMigrator(k).Migrate2to3(ctx))

	p := k.GetParams(ctx)
	require.False(t, p.DynamicBurnTaxEnabled)
	require.Equal(t, legacy.BurnTaxRate, p.BurnTaxRate)
	require.Equal(t, legacy.GasPrices, p.GasPrices)
	require.Equal(t, types.DefaultBurnTaxRateMin, p.BurnTaxRateMin)
	require.Equal(t, types.DefaultBurnTaxRateMax, p.BurnTaxRateMax)
	require.Equal(t, types.DefaultTargetBlockVolume, p.TargetBlockVolume)
	require.Equal(t, types.DefaultRateUpdateInterval, p.RateUpdateInterval)
	require.Equal(t, legacy.BurnTaxRate, k.GetBurnTaxRate(ctx))

	// governance can enable it with only the flag flipped
	p.DynamicBurnTaxEnabled = true
	enableDynamic(t, k, ctx, p)
	require.Equal(t, legacy.BurnTaxRate, k.GetBurnTaxRate(ctx))
}

func TestRateOnlyChangesEveryInterval(t *testing.T) {
	k, ctx := setupKeeper(t)
	p := testDynamicParams()
	p.RateUpdateInterval = 10
	enableDynamic(t, k, ctx, p)
	start := k.GetBurnTaxRate(ctx)

	// high volume every block: ema follows each block, rate waits for the interval
	for h := int64(1); h < 10; h++ {
		ctx = ctx.WithBlockHeight(h)
		k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 30_000)), start)
		k.UpdateDynamicBurnTaxRate(ctx)
		require.Equal(t, start, k.GetBurnTaxRate(ctx), "height %d", h)
		state, _ := k.GetDynamicBurnTaxState(ctx)
		require.Equal(t, sdkmath.LegacyNewDec(3_000_000), state.VolumeEma)
	}

	ctx = ctx.WithBlockHeight(10)
	k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 30_000)), start)
	k.UpdateDynamicBurnTaxRate(ctx)
	require.True(t, k.GetBurnTaxRate(ctx).GT(start))
	require.Equal(t, start, k.GetGraceBurnTaxRate(ctx))

	// next interval with target volume: rate stays, grace window closes
	for h := int64(11); h <= 20; h++ {
		ctx = ctx.WithBlockHeight(h)
		k.SetDynamicBurnTaxState(ctx, func() types.DynamicBurnTaxState {
			s, _ := k.GetDynamicBurnTaxState(ctx)
			s.VolumeEma = sdkmath.LegacyNewDecFromInt(p.TargetBlockVolume)
			return s
		}())
		k.RecordBlockTaxProceeds(ctx, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 10_000)), k.GetBurnTaxRate(ctx))
		k.UpdateDynamicBurnTaxRate(ctx)
	}
	require.Equal(t, k.GetBurnTaxRate(ctx), k.GetGraceBurnTaxRate(ctx))
}

func TestCurrentRateClampedAfterBoundsChange(t *testing.T) {
	k, ctx := setupKeeper(t)
	p := testDynamicParams()
	enableDynamic(t, k, ctx, p)

	// governance lowers the max below the running rate
	p.BurnTaxRateMax = sdkmath.LegacyNewDecWithPrec(8, 3)
	enableDynamic(t, k, ctx, p)
	require.Equal(t, p.BurnTaxRateMax, k.GetBurnTaxRate(ctx))
	require.Equal(t, p.BurnTaxRateMax, k.GetGraceBurnTaxRate(ctx))
}
