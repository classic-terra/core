package keeper

import (
	"fmt"

	"github.com/classic-terra/core/v4/x/market/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

// GetMarketAccount returns market ModuleAccount
func (k Keeper) GetMarketAccount(ctx sdk.Context) authtypes.ModuleAccountI {
	return k.AccountKeeper.GetModuleAccount(ctx, types.ModuleName)
}

// EnsureMarketAccumulatorAccount returns the accumulator's module account, creating it
// if needed. Until the upgrade that introduces it, the accumulator address can receive
// coins like any other address, which stores a normal account there. Module transfers
// panic on such an account, so it is replaced by a module account with the same account
// number and sequence. Its balance is not affected.
func (k Keeper) EnsureMarketAccumulatorAccount(ctx sdk.Context) authtypes.ModuleAccountI {
	addr := k.AccountKeeper.GetModuleAddress(types.AccumulatorModuleName)
	if addr == nil {
		panic(fmt.Sprintf("%s module account has not been set", types.AccumulatorModuleName))
	}

	account := k.AccountKeeper.GetAccount(ctx, addr)
	if account != nil {
		if _, ok := account.(authtypes.ModuleAccountI); !ok {
			baseAccount := authtypes.NewBaseAccount(addr, nil, account.GetAccountNumber(), account.GetSequence())
			k.AccountKeeper.SetModuleAccount(ctx, authtypes.NewModuleAccount(baseAccount, types.AccumulatorModuleName))
		}
	}

	return k.AccountKeeper.GetModuleAccount(ctx, types.AccumulatorModuleName)
}
