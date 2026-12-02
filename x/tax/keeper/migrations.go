package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrator is a struct for handling in-place store migrations.
type Migrator struct {
	keeper Keeper
}

// NewMigrator returns a new Migrator.
func NewMigrator(keeper Keeper) Migrator {
	return Migrator{keeper: keeper}
}

// Migrate2to3 fills the dynamic burn tax params with their defaults. The
// dynamic burn tax stays disabled, the static burn_tax_rate keeps applying
// until governance enables it.
func (m Migrator) Migrate2to3(ctx sdk.Context) error {
	params := m.keeper.GetParams(ctx).WithDynamicBurnTaxDefaults()
	params.DynamicBurnTaxEnabled = false
	return m.keeper.SetParams(ctx, params)
}
