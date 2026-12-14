package types

import (
	"encoding/json"
	"errors"
	"fmt"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
)

// NewGenesisState creates a new GenesisState object
func NewGenesisState(terraPoolDelta math.LegacyDec, params Params) *GenesisState {
	return &GenesisState{
		TerraPoolDelta: terraPoolDelta,
		Params:         params,
	}
}

// DefaultGenesisState returns raw genesis raw message for testing
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		TerraPoolDelta: math.LegacyZeroDec(),
		Params:         DefaultParams(),
	}
}

// ValidateGenesis validates the provided market genesis state
func ValidateGenesis(data *GenesisState) error {
	if data.LastEpochHeight < 0 {
		return fmt.Errorf("last epoch height cannot be negative: %d", data.LastEpochHeight)
	}
	// Without a started epoch the first block runs one, which defeats the waiting period
	if data.ActivationPending && data.LastEpochHeight == 0 {
		return errors.New("activation cannot be pending before an epoch has started")
	}
	return data.Params.Validate()
}

// GetGenesisStateFromAppState returns x/market GenesisState given raw application
// genesis state.
func GetGenesisStateFromAppState(cdc codec.JSONCodec, appState map[string]json.RawMessage) *GenesisState {
	var genesisState GenesisState

	if appState[ModuleName] != nil {
		cdc.MustUnmarshalJSON(appState[ModuleName], &genesisState)
	}

	return &genesisState
}
