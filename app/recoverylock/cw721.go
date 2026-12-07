package recoverylock

import (
	"context"
	"encoding/json"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
)

// CW721OwnerQueryGas is the gas limit of the owner_of query that
// checkCW721Approval makes. The gas the query uses, at most this limit, is
// charged to the transaction's gas meter.
const CW721OwnerQueryGas = 1_000_000

// ContractQuerier is the part of the wasm keeper the cw721 check needs.
type ContractQuerier interface {
	QuerySmart(ctx context.Context, contractAddr sdk.AccAddress, req []byte) ([]byte, error)
}

// SetContractQuerier sets the wasm keeper, which is built after the lock.
func (l *Lock) SetContractQuerier(q ContractQuerier) { l.querier = q }

// cw721Moves lists the cw721 messages that move or destroy a token and the
// field that names where the token goes. burn has no destination.
var cw721Moves = []struct{ action, destination string }{
	{"transfer_nft", "recipient"},
	{"send_nft", "contract"},
	{"burn", ""},
}

// checkCW721Approval refuses a contract execute from a sender that is not
// listed, which moves or burns a cw721 token whose current owner is a listed
// address, unless the token goes to the recovery address (transfer_nft with
// that recipient, send_nft with that contract). Approvals and operators given
// before activation stay in contract storage and let the spender, not the
// listed wallet, sign these messages. The cw721 message does not name the
// owner, so the owner is read from the contract with an owner_of query. The
// match is loose like the cw20 one (top-level key and a string token_id, any
// other fields). If the query fails, runs out of its gas limit or returns no
// owner address, the message is left alone. Listed senders are restricted by
// the rules and the nested and dispatch checks already.
func (l *Lock) checkCW721Approval(ctx sdk.Context, msg sdk.Msg) error {
	execute, ok := msg.(*wasmtypes.MsgExecuteContract)
	if !ok || l.querier == nil {
		return nil
	}
	if sender, err := l.addr.StringToBytes(execute.Sender); err == nil && l.cfg.isListed(sender) {
		return nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(execute.Msg, &top) != nil {
		return nil
	}
	for _, move := range cw721Moves {
		raw, ok := top[move.action]
		if !ok {
			continue
		}
		var body map[string]json.RawMessage
		if json.Unmarshal(raw, &body) != nil {
			continue
		}
		var tokenID string
		if json.Unmarshal(body["token_id"], &tokenID) != nil {
			continue
		}
		contract, err := l.addr.StringToBytes(execute.Contract)
		if err != nil {
			continue
		}
		owner, ok := l.cw721Owner(ctx, contract, tokenID)
		if !ok || !l.cfg.isListed(owner) {
			continue
		}
		if move.destination != "" {
			destination, ok := l.addressField(body, move.destination)
			if ok && l.cfg.isRecovery(owner, destination) {
				continue
			}
		}
		return lockedf("cw721 %s of a token of a listed owner may only move it to the recovery address", move.action)
	}
	return nil
}

// cw721Owner returns the owner of tokenID from an owner_of smart query. The
// query runs on a gas meter limited to CW721OwnerQueryGas, and the gas it
// used (the limit if it ran out) is then charged to the context's gas meter.
// It runs with an empty set of contracts loaded in the transaction, so it
// neither gets nor gives the wasm discount for a contract already loaded in
// this transaction, and the gas of everything else in the transaction stays
// as it is without the lock.
func (l *Lock) cw721Owner(ctx sdk.Context, contract sdk.AccAddress, tokenID string) (owner []byte, ok bool) {
	req, err := json.Marshal(map[string]map[string]string{"owner_of": {"token_id": tokenID}})
	if err != nil {
		return nil, false
	}
	meter := storetypes.NewGasMeter(CW721OwnerQueryGas)
	qctx := wasmtypes.WithTxContracts(ctx.WithGasMeter(meter), wasmtypes.NewTxContracts())
	res, err := l.querySmart(qctx, contract, req)
	ctx.GasMeter().ConsumeGas(meter.GasConsumedToLimit(), "recovery lock: cw721 owner_of query")
	if err != nil {
		return nil, false
	}
	var resp struct {
		Owner string `json:"owner"`
	}
	if json.Unmarshal(res, &resp) != nil {
		return nil, false
	}
	owner, err = l.addr.StringToBytes(resp.Owner)
	return owner, err == nil
}

// querySmart runs the query and turns an out of gas panic of the query's own
// gas meter into an error. Any other panic is passed on.
func (l *Lock) querySmart(ctx sdk.Context, contract sdk.AccAddress, req []byte) (res []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			oog, isOOG := r.(storetypes.ErrorOutOfGas)
			if !isOOG {
				panic(r)
			}
			err = lockedf("owner_of query out of gas: %s", oog.Descriptor)
		}
	}()
	return l.querier.QuerySmart(ctx, contract, req)
}

// ContractDecorator checks on-chain contract state after signature and fee verification.
type ContractDecorator struct{ L *Lock }

// AnteHandle refuses a transaction whose contract executes move or burn a
// cw721 token of a listed owner through an approval, while the lock is
// active.
func (d ContractDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if d.L.active(ctx) {
		for _, m := range tx.GetMsgs() {
			if err := d.L.checkContractState(ctx, m); err != nil {
				return ctx, err
			}
		}
	}
	return next(ctx, tx, simulate)
}

// checkContractState applies checkCW721Approval to msg and, recursively, to
// the messages wrapped in an authz MsgExec. Decorator has already decoded
// every wrapped message and refused the ones that do not decode.
func (l *Lock) checkContractState(ctx sdk.Context, msg sdk.Msg) error {
	if err := l.checkCW721Approval(ctx, msg); err != nil {
		return err
	}
	exec, ok := msg.(*authz.MsgExec)
	if !ok {
		return nil
	}
	inner, err := exec.GetMessages()
	if err != nil {
		return errorsmod.Wrap(sdkerrors.ErrInvalidRequest, err.Error())
	}
	for _, m := range inner {
		if err := l.checkContractState(ctx, m); err != nil {
			return err
		}
	}
	return nil
}
