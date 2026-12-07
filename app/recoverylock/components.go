package recoverylock

import (
	"context"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	taxtypes "github.com/classic-terra/core/v4/x/tax/types"
	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// SendRestriction returns the coin rule for bank.AppendSendRestriction: coins
// leaving a listed address may go to its registered recovery address, or to
// the fee collector as the burn tax of an admitted send under reverse charge
// (see isTaxDebit). SendCoins and InputOutputCoins apply this rule to fees,
// bank sends, IBC escrow or burns, module deposits and contract funds.
func (l *Lock) SendRestriction() banktypes.SendRestrictionFn {
	return func(ctx context.Context, from, to sdk.AccAddress, amount sdk.Coins) (sdk.AccAddress, error) {
		sctx := sdk.UnwrapSDKContext(ctx)
		if !l.active(sctx) || !l.cfg.isListed(from) || l.cfg.isRecovery(from, to) ||
			l.isTaxDebit(sctx, from, to, amount) {
			return to, nil
		}
		return nil, lockedf("coins of %s may only go to the recovery address", from)
	}
}

// StakingBank wraps the bank keeper given to x/staking. DelegateCoins does not
// apply the send restriction, so a new delegation from the balance of a
// listed address is rejected at the keeper boundary. The message rules
// stop redelegation and cancel unbonding in ante and message dispatch.
type StakingBank struct {
	stakingtypes.BankKeeper
	L *Lock
}

// DelegateCoinsFromAccountToModule applies the lock to the direct staking
// debit.
func (b StakingBank) DelegateCoinsFromAccountToModule(ctx context.Context, sender sdk.AccAddress, module string, amt sdk.Coins) error {
	l, sctx := b.L, sdk.UnwrapSDKContext(ctx)
	if l.active(sctx) && l.cfg.isListed(sender) {
		return lockedf("%s may not delegate", sender)
	}
	return b.BankKeeper.DelegateCoinsFromAccountToModule(ctx, sender, module, amt)
}

// Router wraps the message router held by the authz, CosmWasm, IBC transfer
// and interchain accounts keepers. BaseApp runs top-level messages on its
// original router after ante applies the rules and fee payer requirement.
//
// During activation, routed messages cannot have a listed signer at any
// depth. Listed signers require a top-level transaction with a fee payer.
type Router struct {
	Inner baseapp.MessageRouter
	L     *Lock
}

// Handler returns the inner handler wrapped with the lock check.
func (r Router) Handler(msg sdk.Msg) baseapp.MsgServiceHandler { return r.wrap(r.Inner.Handler(msg)) }

// HandlerByTypeURL returns the inner handler wrapped with the lock check.
func (r Router) HandlerByTypeURL(typeURL string) baseapp.MsgServiceHandler {
	return r.wrap(r.Inner.HandlerByTypeURL(typeURL))
}

func (r Router) wrap(h baseapp.MsgServiceHandler) baseapp.MsgServiceHandler {
	if h == nil {
		return nil
	}
	return func(ctx sdk.Context, msg sdk.Msg) (*sdk.Result, error) {
		if r.L.active(ctx) {
			involved, err := r.L.checkMsg(ctx, msg, 0)
			if err != nil {
				return nil, err
			}
			if involved {
				return nil, lockedf("listed accounts may act only in transactions paid by a fee payer")
			}
			if err := r.L.checkCW721Approval(ctx, msg); err != nil {
				return nil, err
			}
			if execute, ok := msg.(*wasmtypes.MsgExecuteContract); ok {
				ctx = ctx.WithValue(dispatchCheckedKey{}, execute)
			}
		}
		return h(ctx, msg)
	}
}

// taxDebitsKey marks a transaction that passed the Decorator with a listed
// signer. BaseApp passes the ante context, with its values, to message
// execution. The value lists the top-level bank sends of listed wallets (all
// of them to the wallet's recovery address, the rules allow nothing else).
// Only the coin rule of a listed source reads it, so unlisted accounts and
// inactive windows are unaffected.
type taxDebitsKey struct{}

type taxDebit struct {
	owner sdk.AccAddress
	coins sdk.Coins
}

var feeCollector = authtypes.NewModuleAddress(authtypes.FeeCollectorName)

// taxDebits returns the principal of every top-level MsgSend and MsgMultiSend
// input of a listed wallet. The x/tax bank message server computes the burn
// tax of a reverse charge from exactly these amounts.
func (l *Lock) taxDebits(msgs []sdk.Msg) []taxDebit {
	var debits []taxDebit
	add := func(owner string, coins sdk.Coins) {
		addr, err := l.addr.StringToBytes(owner)
		if err != nil || !l.cfg.isListed(addr) {
			return
		}
		debits = append(debits, taxDebit{owner: addr, coins: coins})
	}
	for _, m := range msgs {
		switch msg := m.(type) {
		case *banktypes.MsgSend:
			add(msg.FromAddress, msg.Amount)
		case *banktypes.MsgMultiSend:
			for _, input := range msg.Inputs {
				add(input.Address, input.Coins)
			}
		}
	}
	return debits
}

// isTaxDebit matches the burn tax debit that x/tax DeductTax makes from a
// listed sender under reverse charge: the transaction passed the Decorator,
// the fee decorator set reverse charge (the fee did not cover the tax), the
// destination is the fee collector and the amount equals the tax of one of
// the transaction's bank sends of this wallet. With a fee that covers the tax
// the post handler charges the fee payer instead and no exception is needed.
func (l *Lock) isTaxDebit(ctx sdk.Context, from, to sdk.AccAddress, amount sdk.Coins) bool {
	if l.tax == nil || !to.Equals(feeCollector) || amount.IsZero() {
		return false
	}
	if reverse, ok := ctx.Value(taxtypes.ContextKeyTaxReverseCharge).(bool); !ok || !reverse {
		return false
	}
	debits, ok := ctx.Value(taxDebitsKey{}).([]taxDebit)
	if !ok {
		return false
	}
	for _, d := range debits {
		if from.Equals(d.owner) && amount.Equal(l.tax.ComputeTax(ctx, d.coins)) {
			return true
		}
	}
	return false
}

// Decorator is the ante decorator. Place it before any fee deduction and
// before signature verification. BaseApp discards ante state on error.
type Decorator struct{ L *Lock }

// AnteHandle rejects a transaction that involves a listed address (as signer
// of a message at any depth, as fee payer or as fee granter) unless every
// message with a listed signer is allowed and the fee is paid by the
// configured fee payer set, without a fee granter, and is not zero.
func (d Decorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	l := d.L
	if !l.active(ctx) {
		return next(ctx, tx, simulate)
	}
	msgs := tx.GetMsgs()
	if len(msgs) == 0 {
		// Nothing to check, and FeePayer() would panic on an empty signer
		// list. baseapp refuses transactions without messages before the
		// ante handler runs.
		return next(ctx, tx, simulate)
	}
	involved := false
	for _, m := range msgs {
		sub, err := l.checkMsg(ctx, m, 0)
		if err != nil {
			return ctx, err
		}
		if _, setsWithdrawAddress := m.(*distrtypes.MsgSetWithdrawAddress); sub && setsWithdrawAddress && len(msgs) != 1 {
			return ctx, lockedf("set the withdraw address in a separate transaction")
		}
		involved = involved || sub
	}
	feeTx, ok := tx.(sdk.FeeTx)
	if !ok {
		if involved {
			return ctx, lockedf("transaction without fee information")
		}
		return next(ctx, tx, simulate)
	}
	payer := feeTx.FeePayer()
	granter, granterSet := feeGranter(feeTx)
	if l.cfg.isListed(payer) || l.cfg.isListed(granter) {
		involved = true
	}
	if involved {
		if !l.cfg.isFeePayer(payer) {
			return ctx, lockedf("fee must be paid by one of the configured fee payers")
		}
		if granterSet {
			return ctx, lockedf("fee grants are not allowed")
		}
		if feeTx.GetFee().IsZero() {
			return ctx, lockedf("fee must not be zero")
		}
		if debits := l.taxDebits(msgs); len(debits) != 0 {
			ctx = ctx.WithValue(taxDebitsKey{}, debits)
		}
	}
	return next(ctx, tx, simulate)
}

// feeGranter reports whether a granter is set even if its address is malformed.
func feeGranter(feeTx sdk.FeeTx) (granter sdk.AccAddress, set bool) {
	defer func() {
		if recover() != nil {
			granter, set = nil, true
		}
	}()
	granter = feeTx.FeeGranter()
	return granter, len(granter) != 0
}
