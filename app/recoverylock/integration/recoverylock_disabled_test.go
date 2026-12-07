package integration_test

import (
	"testing"

	"github.com/classic-terra/core/v4/app/recoverylock"
	apptesting "github.com/classic-terra/core/v4/app/testing"
	core "github.com/classic-terra/core/v4/types"
	"github.com/stretchr/testify/require"
)

// TestRecoveryLockDisabledByDefault checks that the committed configuration
// leaves the app without a lock.
func TestRecoveryLockDisabledByDefault(t *testing.T) {
	a := apptesting.SetupApp(t, "lockdev-1")
	require.Nil(t, a.RecoveryLock)
}

func TestRecoveryLockAccountPrefix(t *testing.T) {
	require.Equal(t, core.Bech32PrefixAccAddr, recoverylock.AccountPrefix)
}

func TestRecoveryLockMainnetIDInMemoryFixture(t *testing.T) {
	a := apptesting.SetupApp(t, core.ColumbusChainID)
	require.Nil(t, a.RecoveryLock)
}
