package recoverylock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Token exits use the exact fields accepted by the checksum's contract kind.
const (
	contractCW20  = "cw20"
	contractCW721 = "cw721"
)

var uintRe = regexp.MustCompile(`^[0-9]{1,39}$`)

type fieldKind int

const (
	fieldRecovery fieldKind = iota // must equal the recovery address
	fieldAddr                      // any valid address
	fieldUint                      // decimal integer string
	fieldString                    // non-empty string
)

// contractExits lists the allowed execute messages and their exact fields.
var contractExits = map[string]map[string]map[string]fieldKind{
	contractCW20: {
		"transfer":           {"recipient": fieldRecovery, "amount": fieldUint},
		"decrease_allowance": {"spender": fieldAddr, "amount": fieldUint},
	},
	contractCW721: {
		"transfer_nft": {"recipient": fieldRecovery, "token_id": fieldString},
		"revoke":       {"spender": fieldAddr, "token_id": fieldString},
		"revoke_all":   {"operator": fieldAddr},
	},
}

// checkContractExit checks a contract execute message against the allowed
// shapes. recovery is the canonical bech32 recovery address; validAddr
// reports whether a string is a valid account address for the chain.
func checkContractExit(msg []byte, kind, recovery string, validAddr func(string) error) error {
	v, err := strictJSON(msg)
	if err != nil {
		return fmt.Errorf("contract message: %w", err)
	}
	top, ok := v.(map[string]any)
	if !ok || len(top) != 1 {
		return errors.New("contract message must be an object with exactly one key")
	}
	for _, k := range slices.Sorted(maps.Keys(top)) {
		x := top[k]
		fields, ok := contractExits[kind][k]
		if !ok {
			return fmt.Errorf("contract message %q is not an allowed %s token exit", k, kind)
		}
		body, ok := x.(map[string]any)
		if !ok {
			return fmt.Errorf("contract message %q must hold an object", k)
		}
		if len(body) != len(fields) {
			return fmt.Errorf("contract message %q must have exactly the fields %s", k, fieldNames(fields))
		}
		for _, name := range sortedFieldNames(fields) {
			kind := fields[name]
			raw, present := body[name]
			if !present {
				return fmt.Errorf("contract message %q must have exactly the fields %s", k, fieldNames(fields))
			}
			val, ok := raw.(string)
			if !ok || val == "" {
				return fmt.Errorf("contract message %q field %s must be a non-empty string", k, name)
			}
			switch kind {
			case fieldRecovery:
				if val != recovery {
					return fmt.Errorf("contract message %q field %s must be the recovery address", k, name)
				}
			case fieldAddr:
				if validAddr == nil {
					return errors.New("no address check configured")
				}
				if err := validAddr(val); err != nil {
					return fmt.Errorf("contract message %q field %s: %w", k, name, err)
				}
			case fieldUint:
				if !uintRe.MatchString(val) {
					return fmt.Errorf("contract message %q field %s must be a decimal integer string", k, name)
				}
			}
		}
	}
	return nil
}

func fieldNames(f map[string]fieldKind) string {
	return strings.Join(sortedFieldNames(f), " and ")
}

func sortedFieldNames(f map[string]fieldKind) []string {
	return slices.Sorted(maps.Keys(f))
}

// strictJSON decodes one JSON value and refuses duplicate object keys at any
// depth and any data after the value. Numbers are kept as json.Number.
func strictJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

const maxJSONDepth = 32

func strictValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, errors.New("JSON nested too deeply")
	}
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := t.(type) {
	case json.Delim:
		switch d {
		case '{':
			m := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := kt.(string)
				if !ok {
					return nil, errors.New("object key is not a string")
				}
				if _, dup := m[k]; dup {
					return nil, fmt.Errorf("duplicate JSON key %q", k)
				}
				x, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				m[k] = x
			}
			if _, err := dec.Token(); err != nil { // '}'
				return nil, err
			}
			return m, nil
		case '[':
			var a []any
			for dec.More() {
				x, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, x)
			}
			if _, err := dec.Token(); err != nil { // ']'
				return nil, err
			}
			return a, nil
		}
		return nil, fmt.Errorf("unexpected %v", d)
	default:
		return t, nil
	}
}
