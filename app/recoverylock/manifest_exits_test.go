package recoverylock

import (
	"context"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"testing"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	"github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

type manifestCodeReader struct {
	hash []byte
}

func (r manifestCodeReader) GetContractInfo(_ context.Context, _ sdk.AccAddress) *wasmtypes.ContractInfo {
	return &wasmtypes.ContractInfo{CodeID: 1}
}

func (r manifestCodeReader) GetCodeInfo(_ context.Context, _ uint64) *wasmtypes.CodeInfo {
	return &wasmtypes.CodeInfo{CodeHash: r.hash}
}

func TestRecoveryLockManifestContractExits(t *testing.T) {
	ac := address.NewBech32Codec(AccountPrefix)
	cfg, manifest, err := loadConfig(listedFile, scheduledManifest(t), ac, nil, false)
	require.NoError(t, err)
	require.Len(t, cfg.recoveries, 719)

	sender := strings.SplitN(string(listedFile), "\n", 2)[0]
	signer, err := ac.StringToBytes(sender)
	require.NoError(t, err)
	recovery := manifest.RecoveryAddress
	fixtures := map[string]string{
		"103c0c185c671822c9ab1d0a0fba63d0dd2344ceea3404f910e66ae673653d0f": "garuda-staking",
		"12de9bb8a3f14e36c71fff238c444a20a46ac7c6cffcce3ab25f81b7f562768b": "terraport-locked-staking",
		"1b2b09c1f8933bdb9d953ab5afea63be023785b0a6e51a4bb7e570f95caae1b1": contractCW20,
		"2b2fb6562ca48f4e6f18f2a6a9d8799c7407883a3b67ccb40f2c11ff99577b1f": contractCW20,
		"2b64cb24bb3f9ec10b9c0235625f3b32d8a261672f27e8e408033fd3c493b069": "terraport-dynamic-staking",
		"3955bded5b8ab05de8a263ade12ae9e1ec4f9935a729d0560734b647365b90cc": contractCW20,
		"3e2aea999ff0ecf8350cbeb1fcbce628ba365148fdf11fbe97f068875592a830": contractCW20,
		"427bdc4d07dd7ab31affbf19be540135aaa6cb4edbc372759ab2034960d1386e": contractCW20,
		"433b90bec9aa7bb8f7ac4c4597d7f95e112f4c4f5813fec1360eb2519058053c": "terraport-farm",
		"4ca0ee9fd9d3bb55e9a69545388596ea9b0bf39eef48d67c488fce2603d10030": contractCW20,
		"6ba9954319cb2ce9c4f4f76b6481163c22053191fd8d44fc4ea0f9758fc7bb81": "astroport-generator",
		"7c7de408e1081c72947567e4d002456b2eb95c66517e4d955a401c453b1881a2": contractCW20,
		"822ca2ce96bb3bc7166b6cb0c35a736559fff974b2971d3ca7e6451fbb184bf5": "terraport-dynamic-staking",
		"8b2d777e5aca7dbe7b3a861f3353aff2f62b21c080332273c54fd8f9965433ae": contractCW20,
		"8ff9f7840b71cab402c35b305b7edbb46dbb4da51f3dc8281277bbf62765739e": contractCW20,
		"941864494490036ea1965d132058c1c5c443eb2849edf930c7454e34a689d923": contractCW20,
		"953ad60cf6d8c9631b99adc84c3abf4083815743f86ff81b2a422fdfdf5f95c0": contractCW20,
		"ae2caa20d5823d62d41ef3ea31af67497dc0895d7213b309146b58440193bbb8": contractCW20,
		"b306e7ab34c071be3bf739db65309af75a4a1bb9d957bb53d13d5d867f35b29b": "bonded-token-rewards",
		"c0a731d937a3d4996d839d2f95ae0fdcff0a1c26365947f28e9482516d39a56c": "juris-vesting",
		"daffbb4278dab87fdfdb7e7beb4f68ec6f8330eee8d34bd1788efd467f0f4dda": "juris-bonding",
		"f15717d14d8cc3b81d67842a2e364df02a3c650fc9f08055022b5a51ea1c685b": contractCW20,
	}

	shapes := map[string]struct {
		allow []string
		deny  []string
	}{
		"astroport-generator": {
			allow: []string{`{"emergency_withdraw":{"lp_token":"` + sender + `"}}`},
			deny:  []string{`{"emergency_withdraw":{"lp_token":"` + sender + `","account":"` + sender + `"}}`},
		},
		"bonded-token-rewards": {
			allow: []string{`{"claim_rewards":{}}`},
			deny:  []string{`{"claim_rewards":{"recipient":"` + sender + `"}}`},
		},
		contractCW20: {
			allow: []string{`{"transfer":{"recipient":"` + recovery + `","amount":"1"}}`},
			deny: []string{
				`{"transfer":{"recipient":"` + sender + `","amount":"1"}}`,
				`{"transfer":{"recipient":"` + recovery + `","amount":1}}`,
			},
		},
		"garuda-staking": {
			allow: []string{`{"withdraw":{}}`},
			deny:  []string{`{"unstake":{"amount":"957000000"}}`},
		},
		"juris-bonding": {
			allow: []string{
				`{"withdraw_rewards":{}}`,
				`{"withdraw_released":{"position_ids":["582"]}}`,
				`{"withdraw_released":{}}`,
				`{"unstake":{"amount":"56362079725340"}}`,
				`{"unstake":{"amount":"1","position_id":"582"}}`,
			},
			deny: []string{
				`{"withdraw_rewards":{"receiver":"` + sender + `"}}`,
				`{"withdraw_released":{"position_ids":[582]}}`,
				`{"unstake":{"amount":1}}`,
			},
		},
		"juris-vesting": {
			allow: []string{`{"claim":{}}`},
			deny:  []string{`{"claim":{"receiver":"` + sender + `"}}`},
		},
		"terraport-dynamic-staking": {
			allow: []string{
				`{"claim_rewards":{}}`, `{"withdraw_unlocked":{}}`,
				`{"unstake":{"asset":{"asset_type":"cw20","address":"` + sender + `"},"amount":"8900000"}}`,
			},
			deny: []string{
				`{"unstake":{"asset":{"asset_type":"cw20","address":"` + sender + `","recipient":"` + sender + `"},"amount":"1"}}`,
				`{"unstake":{"asset":{"asset_type":["cw20"],"address":"` + sender + `"},"amount":"1"}}`,
				`{"unstake":{"asset":{"asset_type":"native","address":"uluna"},"amount":"1"}}`,
				`{"withdraw_unlocked":null}`,
			},
		},
		"terraport-farm": {
			allow: []string{`{"unstake":{"amount":"370306246056"}}`, `{"claim":{}}`},
			deny:  []string{`{"unstake":{}}`, `{"claim":{"amount":"1"}}`},
		},
		"terraport-locked-staking": {
			allow: []string{`{"unstake_all":{"lock_type":1}}`, `{"claim_reward":{"lock_type":5}}`},
			deny:  []string{`{"unstake_all":{"lock_type":6}}`, `{"claim_reward":{"lock_type":"1"}}`},
		},
	}
	require.Equal(t, fixtures, cfg.contractChecksums)
	lock := &Lock{cfg: cfg, addr: ac}
	for _, checksum := range slices.Sorted(maps.Keys(fixtures)) {
		t.Run(checksum, func(t *testing.T) {
			hash, err := hex.DecodeString(checksum)
			require.NoError(t, err)
			lock.SetContractCodes(manifestCodeReader{hash: hash})
			shape := shapes[fixtures[checksum]]
			require.NotEmpty(t, shape.allow)
			require.NotEmpty(t, shape.deny)
			for _, msg := range shape.allow {
				execute := &wasmtypes.MsgExecuteContract{Sender: sender, Contract: sender, Msg: wasmtypes.RawContractMessage(msg)}
				require.NoError(t, lock.checkRule(sdk.Context{}, execute, signer), msg)
			}
			for _, msg := range shape.deny {
				execute := &wasmtypes.MsgExecuteContract{Sender: sender, Contract: sender, Msg: wasmtypes.RawContractMessage(msg)}
				require.Error(t, lock.checkRule(sdk.Context{}, execute, signer), msg)
			}
		})
	}
}
