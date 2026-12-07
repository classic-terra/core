package main

import (
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/classic-terra/core/v4/app"
	"github.com/classic-terra/core/v4/app/recoverylock"
	"github.com/cosmos/cosmos-sdk/codec/address"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

func main() {
	ac := address.NewBech32Codec(recoverylock.AccountPrefix)
	blocked := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(app.GetMaccPerms())) {
		addr, err := ac.BytesToString(authtypes.NewModuleAddress(name))
		if err != nil {
			fail(err)
		}
		blocked[addr] = true
	}
	if err := recoverylock.ValidateReleaseManifest(ac, blocked); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "recovery lock manifest: %v\n", err)
	os.Exit(1)
}
