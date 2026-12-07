package main

import (
	"os"
	"path/filepath"
	"testing"

	"cosmossdk.io/log"
	terraapp "github.com/classic-terra/core/v4/app"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/server"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/stretchr/testify/require"
)

func TestRecoveryLockStartupChainID(t *testing.T) {
	const defaultGenesis = "config/genesis.json"
	const genesis = `{"chain_id":"terra-test-1","app_state":{}}`
	cases := []struct {
		name, path, contents, flag, want string
		genesisFile                      string
	}{
		{name: "default genesis", path: defaultGenesis, contents: genesis, want: "terra-test-1"},
		{name: "flag agrees with genesis", path: defaultGenesis, contents: genesis, flag: "terra-test-1", want: "terra-test-1"},
		{name: "flag overrides genesis", path: defaultGenesis, contents: genesis, flag: "terra-test-2", want: "terra-test-2"},
		{name: "explicit chain ID", flag: "terra-test-1", want: "terra-test-1"},
		{name: "missing genesis", want: "terra-local"},
		{name: "unreadable genesis", path: defaultGenesis, contents: "{", want: "terra-local"},
		{
			name: "genesis outside the default startup path", path: "data/genesis.json",
			genesisFile: "data/genesis.json", contents: genesis, want: "terra-local",
		},
	}
	creator := appCreator{encodingConfig: terraapp.MakeEncodingConfig()}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.path != "" {
				path := filepath.Join(home, tc.path)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(tc.contents), 0o600))
			}
			opts := simtestutil.AppOptionsMap{
				flags.FlagHome: home, flags.FlagChainID: tc.flag,
				server.FlagPruning: "default", "app-db-backend": "memdb",
				"genesis_file": tc.genesisFile,
			}
			app := creator.newApp(log.NewNopLogger(), dbm.NewMemDB(), nil, opts).(*terraapp.TerraApp)
			t.Cleanup(func() { require.NoError(t, app.Close()) })
			require.Equal(t, tc.want, app.ChainID())
			require.Nil(t, app.RecoveryLock)
		})
	}
}
