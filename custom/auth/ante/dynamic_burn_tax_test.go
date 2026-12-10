package ante_test

import (
	sdkmath "cosmossdk.io/math"
	"github.com/classic-terra/core/v4/custom/auth/ante"
	core "github.com/classic-terra/core/v4/types"
	taxkeeper "github.com/classic-terra/core/v4/x/tax/keeper"
	"github.com/classic-terra/core/v4/x/tax/post"
	taxtypes "github.com/classic-terra/core/v4/x/tax/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/testutil/testdata"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/bank/testutil"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// TestDynamicBurnTaxRateRiseAfterFeeEstimation reproduces a wallet that
// computes the fee (= tax, gas price is zero in tests) at the rate of the
// previous update interval, while the rate has risen before the tx is
// included. It runs the full path: ante -> bank msg handler -> post.
func (s *AnteTestSuite) TestDynamicBurnTaxRateRiseAfterFeeEstimation() {
	const (
		initialBalance = int64(10_000_000_000)
		sendAmount     = int64(10_000_000)
	)
	oldRate := sdkmath.LegacyMustNewDecFromStr("0.015")
	newRate := sdkmath.LegacyMustNewDecFromStr("0.016")
	oldTax := oldRate.MulInt64(sendAmount).TruncateInt().Int64() // 150,000
	newTax := newRate.MulInt64(sendAmount).TruncateInt().Int64() // 160,000

	cases := []struct {
		name          string
		previousRate  sdkmath.LegacyDec
		fee           int64
		reverseCharge bool
		// what the sender pays in total (fee + tax) and the recipient gets
		senderCost      int64
		recipientGets   int64
		recordedVolume  int64
		taxRateInCtxEqs sdkmath.LegacyDec
	}{
		{
			name:            "fee at previous rate is accepted within the grace window",
			previousRate:    oldRate,
			fee:             oldTax,
			reverseCharge:   false,
			senderCost:      sendAmount + oldTax,
			recipientGets:   sendAmount,
			recordedVolume:  sendAmount,
			taxRateInCtxEqs: oldRate,
		},
		{
			name:            "fee at current rate is charged at the current rate",
			previousRate:    oldRate,
			fee:             newTax,
			reverseCharge:   false,
			senderCost:      sendAmount + newTax,
			recipientGets:   sendAmount,
			recordedVolume:  sendAmount,
			taxRateInCtxEqs: newRate,
		},
		{
			// without the grace window (rate moved twice) the tx falls back to
			// reverse charge: the fee is kept as gas fee and the full tax is
			// deducted from the sent amount. This is the double charge the
			// grace window avoids for the common case.
			name:            "fee older than the grace window falls back to reverse charge",
			previousRate:    newRate,
			fee:             oldTax,
			reverseCharge:   true,
			senderCost:      sendAmount + oldTax,
			recipientGets:   sendAmount - newTax,
			recordedVolume:  sendAmount,
			taxRateInCtxEqs: newRate,
		},
	}

	for _, c := range cases {
		s.Run(c.name, func() {
			s.SetupTest(true)
			require := s.Require()
			// run as DeliverTx
			s.ctx = s.ctx.WithIsCheckTx(false).WithMinGasPrices(sdk.NewDecCoins())
			require.NoError(s.app.BankKeeper.SetParams(s.ctx, banktypes.DefaultParams()))

			// enable the dynamic burn tax through governance and put the rate
			// right after an update from previousRate to newRate
			th := s.app.TaxKeeper
			params := th.GetParams(s.ctx)
			params.DynamicBurnTaxEnabled = true
			params.BurnTaxRate = oldRate
			_, err := taxkeeper.NewMsgServerImpl(th).UpdateParams(s.ctx, &taxtypes.MsgUpdateParams{Authority: th.GetAuthority(), Params: params})
			require.NoError(err)
			th.SetDynamicBurnTaxState(s.ctx, taxtypes.DynamicBurnTaxState{
				CurrentRate:  newRate,
				PreviousRate: c.previousRate,
				VolumeEma:    sdkmath.LegacyNewDecFromInt(params.TargetBlockVolume),
			})
			require.Equal(newRate, th.GetBurnTaxRate(s.ctx))

			priv1, _, sender := testdata.KeyTestPubAddr()
			_, _, recipient := testdata.KeyTestPubAddr()
			require.NoError(testutil.FundAccount(s.ctx, s.app.BankKeeper, sender, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, initialBalance))))

			msg := banktypes.NewMsgSend(sender, recipient, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, sendAmount)))
			s.txBuilder = s.clientCtx.TxConfig.NewTxBuilder()
			require.NoError(s.txBuilder.SetMsgs(msg))
			s.txBuilder.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, c.fee)))
			s.txBuilder.SetGasLimit(testdata.NewTestGasLimit())
			tx, err := s.CreateTestTx([]cryptotypes.PrivKey{priv1}, []uint64{0}, []uint64{0}, s.ctx.ChainID())
			require.NoError(err)

			mfd := ante.NewFeeDecorator(s.app.AccountKeeper, s.app.BankKeeper, s.app.FeeGrantKeeper, s.app.TaxExemptionKeeper, s.app.TreasuryKeeper, s.app.DistrKeeper, th)
			antehandler := sdk.ChainAnteDecorators(mfd)
			posthandler := sdk.ChainPostDecorators(post.NewTaxDecorator(th, s.app.BankKeeper, s.app.AccountKeeper, s.app.TreasuryKeeper))

			// ante
			newCtx, err := antehandler(s.ctx, tx, false)
			require.NoError(err)
			require.Equal(c.reverseCharge, newCtx.Value(taxtypes.ContextKeyTaxReverseCharge))
			require.Equal(c.taxRateInCtxEqs, newCtx.Value(taxtypes.ContextKeyTaxRate))

			// msg execution through the custom bank msg server
			handler := s.app.MsgServiceRouter().Handler(msg)
			require.NotNil(handler)
			_, err = handler(newCtx, msg)
			require.NoError(err)

			// post
			_, err = posthandler(newCtx, tx, false, true)
			require.NoError(err)

			bk := s.app.BankKeeper
			senderBalance := bk.GetBalance(s.ctx, sender, core.MicroLunaDenom).Amount.Int64()
			require.Equal(c.senderCost, initialBalance-senderBalance, "sender cost")
			require.Equal(c.recipientGets, bk.GetBalance(s.ctx, recipient, core.MicroLunaDenom).Amount.Int64(), "recipient amount")

			// the taxable volume is recorded once, independent of the rate used
			require.Equal(sdkmath.LegacyNewDec(c.recordedVolume), th.GetBlockVolume(s.ctx))
		})
	}
}
