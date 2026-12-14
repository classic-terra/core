package v15_test

import (
	"testing"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	apptesting "github.com/classic-terra/core/v4/app/testing"
	v15 "github.com/classic-terra/core/v4/app/upgrades/v15"
	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/market"
	markettypes "github.com/classic-terra/core/v4/x/market/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/stretchr/testify/suite"
)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

func (s *UpgradeTestSuite) TestUpgradeDelaysSwaps() {
	s.Setup(s.T(), core.ColumbusChainID)
	s.Ctx = s.Ctx.WithBlockHeight(1000)
	k := s.App.MarketKeeper

	// Before v15 no epoch has ever been processed
	s.Ctx.KVStore(s.App.GetKey(markettypes.StoreKey)).Delete(markettypes.EpochLastHeightKey)

	// A running chain has its module versions stored. Without one for market, the
	// migration would treat it as a new module and run its genesis.
	s.Require().NoError(s.App.UpgradeKeeper.SetModuleVersionMap(s.Ctx, module.VersionMap{
		markettypes.ModuleName: market.AppModule{}.ConsensusVersion(),
	}))

	plan := upgradetypes.Plan{Name: v15.UpgradeName, Height: s.Ctx.BlockHeight()}
	s.Require().NoError(s.App.UpgradeKeeper.ApplyUpgrade(s.Ctx, plan))

	s.Require().True(k.IsActivationPending(s.Ctx))
	s.Require().Equal(int64(1000), k.GetLastEpochHeight(s.Ctx))
}
