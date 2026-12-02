//nolint:revive
package v14_7

import (
	"context"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/classic-terra/core/v4/app/keepers"
	"github.com/classic-terra/core/v4/app/upgrades"
	"github.com/cosmos/cosmos-sdk/types/module"
)

// CreateV147UpgradeHandler introduces the dynamic burn tax. The x/tax 2->3
// migration adds the dynamic burn tax params with their defaults and keeps
// the dynamic burn tax disabled; it has to be enabled (and tuned) through a
// governance MsgUpdateParams proposal.
//
// The upgrade name is provisional (v14_6 is taken by the pending wasmvm
// upgrade); the final name is up to the core team when a release is cut.
func CreateV147UpgradeHandler(
	mm *module.Manager,
	cfg module.Configurator,
	_ upgrades.BaseAppParamManager,
	_ *keepers.AppKeepers,
) upgradetypes.UpgradeHandler {
	return func(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		return mm.RunMigrations(ctx, cfg, fromVM)
	}
}
