package recoverylock

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/stretchr/testify/require"
)

func readTestData(t *testing.T) (listed, paramsJSON []byte) {
	t.Helper()
	listed, err := os.ReadFile("testdata/listed.txt")
	require.NoError(t, err)
	paramsJSON, err = os.ReadFile("testdata/params.json")
	require.NoError(t, err)
	return listed, paramsJSON
}

func TestRecoveryLockMainnetRequiresSchedule(t *testing.T) {
	ac := address.NewBech32Codec(AccountPrefix)
	valid := scheduledManifest(t)
	cfg, metadata, err := loadConfig(listedFile, valid, ac, nil, false)
	require.NoError(t, err)
	require.Equal(t, metadata.ActivationHeight, cfg.activationHeight)
	require.Equal(t, metadata.ExpiryTime, cfg.expiryTime)

	var manifest map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(valid, &manifest))
	for _, field := range []string{"activation_height", "expiry_time"} {
		t.Run(field, func(t *testing.T) {
			original := manifest[field]
			t.Cleanup(func() { manifest[field] = original })
			manifest[field] = json.RawMessage(`"SET_BEFORE_TAG"`)
			data, err := json.Marshal(manifest)
			require.NoError(t, err)
			_, _, err = loadConfig(listedFile, data, ac, nil, false)
			require.ErrorContains(t, err, "SET_BEFORE_TAG")
			manifest[field] = json.RawMessage("0")
			data, err = json.Marshal(manifest)
			require.NoError(t, err)
			_, _, err = loadConfig(listedFile, data, ac, nil, false)
			require.ErrorContains(t, err, "must be positive")
		})
	}
	require.Nil(t, MustConfig("lockdev-1", ac, nil, nil))
}

func scheduledManifest(t *testing.T) []byte {
	t.Helper()
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(paramsFile, &manifest))
	example := map[string]int64{
		"activation_height":        20_000_000,
		"estimate_ref_height":      19_990_000,
		"estimate_ref_time":        1_700_000_000,
		"activation_time_estimate": 1_700_060_000,
		"expiry_time":              1_700_060_000 + 2*MinReleaseUnbondingSeconds + ExpiryMarginSeconds,
	}
	for _, field := range slices.Sorted(maps.Keys(example)) {
		if manifest[field] == releasePlaceholder {
			manifest[field] = example[field]
		}
	}
	manifestJSON, err := json.Marshal(manifest)
	require.NoError(t, err)
	return manifestJSON
}

func TestRecoveryLockEmbeddedRoster(t *testing.T) {
	cfg, metadata, err := loadConfig(listedFile, scheduledManifest(t), address.NewBech32Codec(AccountPrefix), nil, false)
	require.NoError(t, err)
	require.NotEmpty(t, cfg.recoveries)
	require.Len(t, cfg.recoveries, metadata.ListCount)
	require.Equal(t, "terra1g2x3rw8gdh0kdr8e8y4ekpa9ss5z70j8sjwlmh", metadata.RecoveryAddress)
	require.Equal(t, []string{
		"terra1mhwea2pnk7td6pt44fwl2r8vx4nhm2dc84acem",
		"terra1m0rl5rjq8djmzm9heqzhwlxd8l7aj4v32yvc0p",
	}, metadata.FeePayers)
}

func TestRecoveryLockDisabledConfigCarriesNoData(t *testing.T) {
	ac := address.NewBech32Codec("terra")
	listed, paramsJSON := readTestData(t)
	disabled := bytes.Replace(paramsJSON, []byte(`"enabled": true`), []byte(`"enabled": false`), 1)
	require.NotEqual(t, paramsJSON, disabled)
	_, _, err := parseConfig(listedFile, disabled, ac, nil, true)
	require.ErrorContains(t, err, "sets fields")
	_, _, err = parseConfig(listed, []byte(`{"enabled":false}`), ac, nil, true)
	require.ErrorContains(t, err, "has entries")
	_, _, err = parseConfig(nil, []byte(`{"enabled": false, "list_count": 0, "fee_payers": []}`), ac, nil, true)
	require.ErrorContains(t, err, "sets fields")
}

func TestRecoveryLockTestDataConfig(t *testing.T) {
	ac := address.NewBech32Codec("terra")
	listed, paramsJSON := readTestData(t)
	cfg, p, err := parseConfig(listed, paramsJSON, ac, nil, true)
	require.NoError(t, err)
	require.True(t, p.Enabled)
	require.True(t, p.TestValues)
	require.Len(t, cfg.recoveries, 3)
	require.Len(t, cfg.feePayers, 8)
	for i := 0; i < 3; i++ {
		digest := sha256.Sum256([]byte(fmt.Sprintf("recoverylock-test-listed-%d", i)))
		key := &secp256k1.PrivKey{Key: digest[:]}
		require.True(t, cfg.isListed(key.PubKey().Address()))
	}
	for i := 0; i < 8; i++ {
		digest := sha256.Sum256([]byte(fmt.Sprintf("recoverylock-test-fee-payer-%d", i)))
		key := &secp256k1.PrivKey{Key: digest[:]}
		require.True(t, cfg.isFeePayer(key.PubKey().Address()))
	}
	for _, wallet := range slices.Sorted(maps.Keys(cfg.recoveries)) {
		destination := cfg.recoveries[wallet]
		require.Contains(t, knownTestAddresses[:], hex.EncodeToString([]byte(wallet)))
		require.Contains(t, knownTestAddresses[:], hex.EncodeToString(destination))
	}
	// release rules refuse the test values
	_, _, err = parseConfig(listed, paramsJSON, ac, nil, false)
	require.ErrorContains(t, err, "test values")
}

func TestRecoveryLockConfigValidation(t *testing.T) {
	ac := address.NewBech32Codec("terra")
	encode := func(i byte) string {
		s, err := ac.BytesToString(bytes.Repeat([]byte{i}, 20))
		require.NoError(t, err)
		return s
	}
	listed := []byte(encode(1) + "\n" + encode(2) + "\n")
	valid := func() params {
		return params{
			RecoveryAddresses:      map[string]string{encode(1): encode(3), encode(2): encode(4)},
			FeePayers:              []string{encode(5), encode(6), encode(7), encode(8), encode(9), encode(10), encode(11), encode(12)},
			ActivationHeight:       20_000_000,
			EstimateRefHeight:      19_990_000,
			EstimateRefTime:        1_700_000_000,
			ActivationTimeEstimate: 1_700_060_000,
			UnbondingSeconds:       MinReleaseUnbondingSeconds,
			ExpiryTime:             1_700_060_000 + 2*MinReleaseUnbondingSeconds + ExpiryMarginSeconds,
			ListCount:              2, ListSHA256: fmt.Sprintf("%x", sha256.Sum256(listed)),
		}
	}
	cfg, err := build(listed, valid(), ac, nil, false)
	require.NoError(t, err)
	require.True(t, cfg.isRecovery(bytes.Repeat([]byte{1}, 20), bytes.Repeat([]byte{3}, 20)))
	require.False(t, cfg.isRecovery(bytes.Repeat([]byte{1}, 20), bytes.Repeat([]byte{4}, 20)))
	latest := valid()
	latest.ExpiryTime = latest.ActivationTimeEstimate + MaxReleaseWindowSeconds
	_, err = build(listed, latest, ac, nil, false)
	require.NoError(t, err)
	_, err = build(listed, valid(), ac, map[string]bool{encode(3): false}, false)
	require.ErrorContains(t, err, "module account")
	for _, tt := range []struct {
		name string
		edit func(*params)
	}{
		{"invalid checksum", func(p *params) { p.ContractChecksums = map[string]string{"aa": "cw20-stake"} }},
		{"unknown contract kind", func(p *params) {
			p.ContractChecksums = map[string]string{strings.Repeat("ab", sha256.Size): "unknown"}
		}},
		{"wrong hash", func(p *params) { p.ListSHA256 = "bad" }},
		{"wrong count", func(p *params) { p.ListCount++ }},
		{"missing recovery", func(p *params) { delete(p.RecoveryAddresses, encode(1)) }},
		{"recovery is listed", func(p *params) { p.RecoveryAddresses[encode(1)] = encode(2) }},
		{"payer is recovery", func(p *params) { p.FeePayers[0] = encode(3) }},
		{"payer is listed", func(p *params) { p.FeePayers[0] = encode(1) }},
		{"duplicate payer", func(p *params) { p.FeePayers[0] = p.FeePayers[1] }},
		{"too few release payers", func(p *params) { p.FeePayers = p.FeePayers[:1] }},
		{"test address", func(p *params) {
			_, paramsJSON := readTestData(t)
			fixtures, err := parseParams(paramsJSON)
			require.NoError(t, err)
			p.FeePayers[0] = fixtures.FeePayers[0]
		}},
		{"test values", func(p *params) { p.TestValues = true }},
		{"bad estimate", func(p *params) { p.ActivationHeight += 10_000_000 }},
		{"short unbonding time", func(p *params) { p.UnbondingSeconds-- }},
		{"early expiry", func(p *params) { p.ExpiryTime-- }},
		{"late expiry", func(p *params) { p.ExpiryTime = p.ActivationTimeEstimate + MaxReleaseWindowSeconds + 1 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := valid()
			tt.edit(&p)
			_, err := build(listed, p, ac, nil, false)
			require.Error(t, err)
		})
	}
}

func TestRecoveryLockStrictParams(t *testing.T) {
	for _, json := range []string{
		`{"List_count":3}`, `{"unknown":3}`, `{"list_count":3,"list_count":3}`,
		`{"recovery_addresses":{"wallet":"destination","wallet":"other"}}`,
		`{"fee_payers":[7]}`, `{"list_count":3} {}`,
		`{"contract_checksums":{"checksum":"cw20","checksum":"cw721"}}`,
	} {
		_, err := parseParams([]byte(json))
		require.Error(t, err, "%s", json)
	}
}

func TestRecoveryLockManifestKeys(t *testing.T) {
	typ := reflect.TypeOf(params{})
	keys := make([]string, 0, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		keys = append(keys, key)
	}
	require.ElementsMatch(t, keys, paramKeys[:])
}
