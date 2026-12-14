package v15_test

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	apptesting "github.com/classic-terra/core/v4/app/testing"
	v15 "github.com/classic-terra/core/v4/app/upgrades/v15"
	core "github.com/classic-terra/core/v4/types"
	"github.com/classic-terra/core/v4/x/market"
	markettypes "github.com/classic-terra/core/v4/x/market/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktestutil "github.com/cosmos/cosmos-sdk/x/bank/testutil"
	"github.com/stretchr/testify/suite"
)

type UpgradeTestSuite struct {
	apptesting.KeeperTestHelper
}

func TestUpgradeTestSuite(t *testing.T) {
	suite.Run(t, new(UpgradeTestSuite))
}

// applyUpgrade runs the v15 handler at height 1000 on a chain without any MM2 state
func (s *UpgradeTestSuite) applyUpgrade(prepare func()) {
	s.Setup(s.T(), core.ColumbusChainID)
	s.Ctx = s.Ctx.WithBlockHeight(1000)
	// Before v15 no epoch has ever been processed
	s.Ctx.KVStore(s.App.GetKey(markettypes.StoreKey)).Delete(markettypes.EpochLastHeightKey)

	// A running chain has its module versions stored. Without one for market, the
	// migration would treat it as a new module and run its genesis.
	s.Require().NoError(s.App.UpgradeKeeper.SetModuleVersionMap(s.Ctx, module.VersionMap{
		markettypes.ModuleName: market.AppModule{}.ConsensusVersion(),
	}))

	prepare()

	plan := upgradetypes.Plan{Name: v15.UpgradeName, Height: s.Ctx.BlockHeight()}
	s.Require().NoError(s.App.UpgradeKeeper.ApplyUpgrade(s.Ctx, plan))
}

func (s *UpgradeTestSuite) TestUpgradeDelaysSwaps() {
	s.applyUpgrade(func() {})

	k := s.App.MarketKeeper
	s.Require().True(k.IsActivationPending(s.Ctx))
	s.Require().Equal(int64(1000), k.GetLastEpochHeight(s.Ctx))
}

// TestUpgradeConvertsAccumulatorAccount covers an account that someone created at the
// accumulator address before the upgrade, which would make every redirected tax panic
func (s *UpgradeTestSuite) TestUpgradeConvertsAccumulatorAccount() {
	addr := authtypes.NewModuleAddress(markettypes.AccumulatorModuleName)
	funds := sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 1_000))
	taxes := sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 1_000_000))
	var number uint64

	s.applyUpgrade(func() {
		ak := s.App.AccountKeeper
		if existing := ak.GetAccount(s.Ctx, addr); existing != nil {
			ak.RemoveAccount(s.Ctx, existing)
		}

		// Before v15 the address is an ordinary one, so anyone can send coins to it
		sender := s.RandomAccountAddresses(1)[0]
		s.FundAcc(sender, funds)
		s.Require().NoError(s.App.BankKeeper.SendCoins(s.Ctx, sender, addr, funds))
		acc := ak.GetAccount(s.Ctx, addr)
		s.Require().IsType(&authtypes.BaseAccount{}, acc)
		number = acc.GetAccountNumber()
		s.Require().Panics(func() { ak.GetModuleAccount(s.Ctx, markettypes.AccumulatorModuleName) })
	})

	acc, ok := s.App.AccountKeeper.GetAccount(s.Ctx, addr).(sdk.ModuleAccountI)
	s.Require().True(ok)
	s.Require().Equal(markettypes.AccumulatorModuleName, acc.GetName())
	s.Require().Equal(number, acc.GetAccountNumber())
	s.Require().Equal(funds, s.App.BankKeeper.GetAllBalances(s.Ctx, addr))

	// Redirected taxes reach the accumulator
	s.App.TreasuryKeeper.SetTaxRedirectRate(s.Ctx, sdkmath.LegacyNewDecWithPrec(50, 2))
	s.Require().NoError(banktestutil.FundModuleAccount(s.Ctx, s.App.BankKeeper, authtypes.FeeCollectorName, taxes))
	s.Require().NoError(s.App.TaxKeeper.ProcessTaxSplits(s.Ctx, taxes))
	s.Require().True(s.App.BankKeeper.GetAllBalances(s.Ctx, addr).IsAllGT(funds))
}
