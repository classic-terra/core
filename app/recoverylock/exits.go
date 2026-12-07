package recoverylock

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// exitField says what an exit message field may hold.
type exitField int

const (
	exitAny               exitField = iota // any value, checked by the contract
	exitAbsent                             // absent or null
	exitPayee                              // absent, null, the signer or the recovery address
	exitUint                               // required decimal integer string
	exitOptionalUint                       // absent, null or a decimal integer string
	exitOptionalIDs                        // absent, null or an array of decimal integer strings
	exitAddress                            // required account address
	exitCW20Asset                          // required Terraport CW20 asset
	exitTerraportLockType                  // required Terraport lock type from 1 to 5
)

// exitKinds lists, per contract kind, the exit and claim messages a listed
// wallet may send to a contract whose code checksum is in the manifest, and
// the fields each message may carry. Exits that make a payment pay the
// signer or the address in a field marked exitPayee. Other fields and
// messages are refused.
//
//	cw20-stake (DAO DAO v1.0.0, v2.1.0): unstake, claim
//	cw20-stake-external-rewards (DAO DAO v1.0.0): claim
//	dao-voting-token-staked (DAO DAO v2.4.0, v2.7.0): unstake, claim
//	dao-voting-cw721-staked (DAO DAO v2.1.0, v2.4.0): unstake, claim_nfts
//	wyndex-stake (WYNDex v2.0.0): unbond, claim, withdraw_rewards
//	wynd-stake (WYND DAO v1.2.1): unbond, claim, withdraw_rewards
//
// For WYND exits, withdraw_rewards pays the receiver or defaults to the
// signer. The owner field must be absent or null.
var exitKinds = map[string]map[string]map[string]exitField{
	"bonded-token-rewards": {
		"claim_rewards": {},
	},
	"astroport-generator": {
		"emergency_withdraw": {"lp_token": exitAddress},
	},
	"garuda-staking": {
		"withdraw": {},
	},
	"juris-bonding": {
		"unstake":           {"amount": exitUint, "position_id": exitOptionalUint},
		"withdraw_released": {"position_ids": exitOptionalIDs},
		"withdraw_rewards":  {},
	},
	"juris-vesting": {
		"claim": {},
	},
	"terraport-dynamic-staking": {
		"claim_rewards":     {},
		"unstake":           {"asset": exitCW20Asset, "amount": exitUint},
		"withdraw_unlocked": {},
	},
	"terraport-farm": {
		"unstake": {"amount": exitUint},
		"claim":   {},
	},
	"terraport-locked-staking": {
		"unstake_all":  {"lock_type": exitTerraportLockType},
		"claim_reward": {"lock_type": exitTerraportLockType},
	},
	"cw20-stake": {
		"unstake": {"amount": exitAny},
		"claim":   {},
	},
	"cw20-stake-external-rewards": {
		"claim": {},
	},
	"dao-voting-token-staked": {
		"unstake": {"amount": exitAny},
		"claim":   {},
	},
	"dao-voting-cw721-staked": {
		"unstake":    {"token_ids": exitAny},
		"claim_nfts": {},
	},
	"wyndex-stake": {
		"unbond":           {"tokens": exitAny, "unbonding_period": exitAny},
		"claim":            {},
		"withdraw_rewards": {"owner": exitAbsent, "receiver": exitPayee},
	},
	"wynd-stake": {
		"unbond":           {"tokens": exitAny, "unbonding_period": exitAny},
		"claim":            {},
		"withdraw_rewards": {"owner": exitAbsent, "receiver": exitPayee},
	},
}

// checkPositionExit checks a contract execute message of a listed signer
// against the exit messages of the contract kind. The JSON is parsed
// strictly (duplicate keys at any level and trailing data are refused); the
// message must have exactly one top-level key holding an object.
func (l *Lock) checkPositionExit(kind string, msg, signer []byte) error {
	msgs := exitKinds[kind]
	v, err := strictJSON(msg)
	if err != nil {
		return lockedf("contract message: %v", err)
	}
	top, ok := v.(map[string]any)
	if !ok || len(top) != 1 {
		return lockedf("contract message must be an object with exactly one key")
	}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		x := top[key]
		fields, ok := msgs[key]
		if !ok {
			return lockedf("contract message %q is not an exit message of a %s contract (only %s)", key, kind, exitNames(msgs))
		}
		body, ok := x.(map[string]any)
		if !ok {
			return lockedf("contract message %q must hold an object", key)
		}
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			switch fields[name] {
			case exitAny, exitUint, exitAddress, exitCW20Asset, exitTerraportLockType:
				if body[name] == nil {
					return lockedf("contract message %q field %s is required", key, name)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(body)) {
			val := body[name]
			kindOf, ok := fields[name]
			if !ok {
				return lockedf("contract message %q field %s is not allowed", key, name)
			}
			switch kindOf {
			case exitAny:
			case exitAbsent:
				if val != nil {
					return lockedf("contract message %q field %s must be absent", key, name)
				}
			case exitPayee:
				if val == nil {
					continue
				}
				s, ok := val.(string)
				if !ok {
					return lockedf("contract message %q field %s must be an address", key, name)
				}
				addr, err := l.addr.StringToBytes(s)
				if err != nil || (!bytes.Equal(addr, signer) && !l.cfg.isRecovery(signer, addr)) {
					return lockedf("contract message %q field %s may only be the wallet or the recovery address", key, name)
				}
			case exitUint, exitOptionalUint, exitOptionalIDs, exitAddress, exitCW20Asset, exitTerraportLockType:
				if !l.validPositionField(kindOf, val) {
					return lockedf("contract message %q field %s has an invalid value", key, name)
				}
			default:
				return lockedf("contract message %q field %s has no check", key, name)
			}
		}
	}
	return nil
}

func (l *Lock) validPositionField(kind exitField, val any) bool {
	switch kind {
	case exitUint, exitOptionalUint:
		return (kind == exitOptionalUint && val == nil) || isExitUint(val)
	case exitOptionalIDs:
		if val == nil {
			return true
		}
		ids, ok := val.([]any)
		if !ok {
			return false
		}
		for _, id := range ids {
			if !isExitUint(id) {
				return false
			}
		}
		return true
	case exitAddress:
		return l.isExitAddress(val)
	case exitCW20Asset:
		asset, ok := val.(map[string]any)
		if !ok || len(asset) != 2 {
			return false
		}
		assetType, ok := asset["asset_type"].(string)
		return ok && assetType == contractCW20 && l.isExitAddress(asset["address"])
	case exitTerraportLockType:
		number, ok := val.(json.Number)
		if !ok {
			return false
		}
		switch number {
		case json.Number("1"), json.Number("2"), json.Number("3"), json.Number("4"), json.Number("5"):
			return true
		}
	}
	return false
}

func isExitUint(val any) bool {
	s, ok := val.(string)
	return ok && uintRe.MatchString(s)
}

func (l *Lock) isExitAddress(val any) bool {
	s, ok := val.(string)
	if !ok {
		return false
	}
	_, err := l.addr.StringToBytes(s)
	return err == nil
}

func exitNames(msgs map[string]map[string]exitField) string {
	return strings.Join(slices.Sorted(maps.Keys(msgs)), ", ")
}

// checkDelegatedRewards restricts payouts when a delegate withdraws a listed
// owner's rewards through a persisted withdrawal delegation.
func (l *Lock) checkDelegatedRewards(msg sdk.Msg) error {
	execute, ok := msg.(*wasmtypes.MsgExecuteContract)
	if !ok {
		return nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(execute.Msg, &top) != nil {
		return nil
	}
	raw, ok := top["withdraw_rewards"]
	if !ok {
		return nil
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	owner, ok := l.addressField(body, "owner")
	if !ok || !l.cfg.isListed(owner) {
		return nil
	}
	if receiver, ok := l.addressField(body, "receiver"); ok && (l.cfg.isRecovery(owner, receiver) || bytes.Equal(receiver, owner)) {
		return nil
	}
	return lockedf("withdraw_rewards of a listed owner may only pay the owner or the recovery address")
}

func (l *Lock) checkWasmSpends(msg sdk.Msg) error {
	if err := l.checkCW20Allowance(msg); err != nil {
		return err
	}
	return l.checkDelegatedRewards(msg)
}
