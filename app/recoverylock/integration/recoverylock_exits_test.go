//go:build recoverylock_test

package integration_test

import (
	"crypto/sha256"
	"fmt"
	"testing"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	"github.com/classic-terra/core/v4/app/recoverylock"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestRecoveryLockPositionExitByChecksum(t *testing.T) {
	f := newLockFixture(t)
	wallet, recovery, other := f.acc(t, f.wallet), f.acc(t, f.recovery), f.acc(t, f.other)
	check := func(kind, body string, funds sdk.Coins, payer sdk.AccAddress) error {
		sum := sha256.Sum256([]byte(kind))
		f.lock.SetContractCodes(fixtureContractCodes{checksum: sum[:]})
		msg := &wasmtypes.MsgExecuteContract{Sender: wallet, Contract: other, Msg: []byte(body), Funds: funds}
		return f.ante(t, f.ctx, f.tx(t, payer, nil, 1, msg))
	}
	for _, tc := range []struct {
		kind   string
		bodies []string
	}{
		{"cw20-stake", []string{`{"unstake":{"amount":"1"}}`, `{"claim":{}}`}},
		{"cw20-stake-external-rewards", []string{`{"claim":{}}`}},
		{"dao-voting-token-staked", []string{`{"unstake":{"amount":"1"}}`, `{"claim":{}}`}},
		{"dao-voting-cw721-staked", []string{`{"unstake":{"token_ids":["1"]}}`, `{"claim_nfts":{}}`}},
		{"wyndex-stake", []string{`{"unbond":{"tokens":"1","unbonding_period":2592000}}`, `{"claim":{}}`, `{"withdraw_rewards":{}}`}},
		{"wynd-stake", []string{
			`{"unbond":{"tokens":"1","unbonding_period":2592000}}`, `{"claim":{}}`,
			`{"withdraw_rewards":{"owner":null,"receiver":null}}`,
			fmt.Sprintf(`{"withdraw_rewards":{"receiver":%q}}`, wallet),
			fmt.Sprintf(`{"withdraw_rewards":{"receiver":%q}}`, recovery),
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			for _, body := range tc.bodies {
				require.NoError(t, check(tc.kind, body, nil, f.payer), "%s", body)
				require.ErrorIs(t, check(tc.kind, body, luna(1), f.payer), recoverylock.ErrLocked)
				require.ErrorIs(t, check(tc.kind, body, nil, f.wallet), recoverylock.ErrLocked)
			}
		})
	}
	for _, tc := range []struct{ kind, body string }{
		{"unknown checksum", `{"claim":{}}`},
		{"cw20-stake-external-rewards", `{"unstake":{"amount":"1"}}`},
		{"cw20-stake", `{"unstake":{}}`},
		{"cw20-stake", `{"unstake":{"amount":null}}`},
		{"cw20-stake", `{"claim":null}`},
		{"cw20-stake", `{"claim":{}} {}`},
		{"cw20-stake", `{"claim":{},"claim":{}}`},
		{"cw20-stake", `{"claim":{"receiver":"unexpected"}}`},
		{"cw20-stake", fmt.Sprintf(`{"transfer":{"recipient":%q,"amount":"1"}}`, recovery)},
		{"wynd-stake", fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":%q}}`, wallet, recovery)},
		{"wynd-stake", fmt.Sprintf(`{"withdraw_rewards":{"receiver":%q}}`, other)},
		{"wynd-stake", `{"withdraw_rewards":{"receiver":[]}}`},
		{"wynd-stake", fmt.Sprintf(`{"withdraw_rewards":{"receiver":%q,"receiver":%q}}`, recovery, other)},
	} {
		require.ErrorIs(t, check(tc.kind, tc.body, nil, f.payer), recoverylock.ErrLocked, "%s %s", tc.kind, tc.body)
	}
}

func TestRecoveryLockDelegatedRewards(t *testing.T) {
	f := newLockFixture(t)
	wallet, recovery, delegate := f.acc(t, f.wallet), f.acc(t, f.recovery), f.acc(t, f.other)
	for _, tc := range []struct {
		body    string
		refused bool
	}{
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q}}`, wallet), true},
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":null}}`, wallet), true},
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":%q}}`, wallet, delegate), true},
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":%q}}`, wallet, wallet), false},
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":%q}}`, wallet, recovery), false},
		{fmt.Sprintf(`{"withdraw_rewards":{"owner":%q,"receiver":%q}}`, delegate, delegate), false},
		{`{"withdraw_rewards":{}}`, false},
	} {
		msg := &wasmtypes.MsgExecuteContract{Sender: delegate, Contract: delegate, Msg: []byte(tc.body)}
		err := f.ante(t, f.ctx, f.tx(t, f.other, nil, 1, msg))
		if tc.refused {
			require.ErrorIs(t, err, recoverylock.ErrLocked)
		} else {
			require.NoError(t, err)
		}
	}
}
