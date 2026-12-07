package recoverylock

import (
	"encoding/json"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// cw20Spends lists the cw20 messages that spend an allowance of "owner" and
// the field that names where the tokens go. burn_from has no destination.
var cw20Spends = []struct{ action, destination string }{
	{"transfer_from", "recipient"},
	{"send_from", "contract"},
	{"burn_from", ""},
}

// checkCW20Allowance restricts stored allowances of listed owners even when
// another account signs. Transfers and sends may deliver only to recovery.
// The check identifies the operation and owner independently of other fields.
func (l *Lock) checkCW20Allowance(msg sdk.Msg) error {
	execute, ok := msg.(*wasmtypes.MsgExecuteContract)
	if !ok {
		return nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(execute.Msg, &top) != nil {
		return nil
	}
	for _, spend := range cw20Spends {
		raw, ok := top[spend.action]
		if !ok {
			continue
		}
		var body map[string]json.RawMessage
		if json.Unmarshal(raw, &body) != nil {
			continue
		}
		owner, ok := l.addressField(body, "owner")
		if !ok || !l.cfg.isListed(owner) {
			continue
		}
		if spend.destination != "" {
			destination, ok := l.addressField(body, spend.destination)
			if ok && l.cfg.isRecovery(owner, destination) {
				continue
			}
		}
		return lockedf("cw20 %s of a listed owner may only move tokens to the recovery address", spend.action)
	}
	return nil
}

func (l *Lock) addressField(body map[string]json.RawMessage, key string) ([]byte, bool) {
	var s string
	if json.Unmarshal(body[key], &s) != nil {
		return nil, false
	}
	addr, err := l.addr.StringToBytes(s)
	return addr, err == nil
}
