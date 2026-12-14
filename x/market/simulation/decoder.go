package simulation

import (
	"bytes"
	"fmt"

	"github.com/classic-terra/core/v4/x/market/types"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/kv"
)

// NewDecodeStore returns a decoder function closure that unmarshals the KVPair's
// Value to the corresponding market type.
func NewDecodeStore(cdc codec.Codec) func(kvA, kvB kv.Pair) string {
	return func(kvA, kvB kv.Pair) string {
		switch {
		case bytes.Equal(kvA.Key[:1], types.TerraPoolDeltaKey):
			var deltaA, deltaB sdk.DecProto
			cdc.MustUnmarshal(kvA.Value, &deltaA)
			cdc.MustUnmarshal(kvB.Value, &deltaB)
			return fmt.Sprintf("%v\n%v", deltaA, deltaB)
		case bytes.Equal(kvA.Key[:1], types.EpochLastHeightKey),
			bytes.Equal(kvA.Key[:1], types.LastOracleTallyTimeKey),
			bytes.Equal(kvA.Key[:1], types.DailyCapResetHeightKey):
			return fmt.Sprintf("%d\n%d", sdk.BigEndianToUint64(kvA.Value), sdk.BigEndianToUint64(kvB.Value))
		case bytes.Equal(kvA.Key[:1], types.TWAPPriceKey):
			var pricesA, pricesB types.PriceSnapshots
			cdc.MustUnmarshal(kvA.Value, &pricesA)
			cdc.MustUnmarshal(kvB.Value, &pricesB)
			return fmt.Sprintf("%v\n%v", pricesA, pricesB)
		case bytes.Equal(kvA.Key[:1], types.DailyCapBaselineKey),
			bytes.Equal(kvA.Key[:1], types.DailyCapUsageKey),
			bytes.Equal(kvA.Key[:1], types.ActivationPendingKey):
			return fmt.Sprintf("%X\n%X", kvA.Value, kvB.Value)
		default:
			panic(fmt.Sprintf("invalid market key prefix %X", kvA.Key[:1]))
		}
	}
}
