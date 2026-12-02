package types

import (
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// OracleKeeper is the subset of the oracle keeper used to value taxes of
// non-uluna denoms in uluna for the dynamic burn tax.
type OracleKeeper interface {
	GetLunaExchangeRate(ctx sdk.Context, denom string) (sdkmath.LegacyDec, error)
}
