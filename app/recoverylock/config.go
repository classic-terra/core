// Package recoverylock enforces a height and time bounded policy for listed wallets.
package recoverylock

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"cosmossdk.io/core/address"
	"cosmossdk.io/log"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
)

//go:embed listed.txt
var listedFile []byte

//go:embed params.json
var paramsFile []byte

// MinReleaseFeePayers is the minimum fee payer set size in release builds.
const MinReleaseFeePayers = 2

// ExpiryMarginSeconds is the margin required in release builds on top of two
// unbonding periods after the estimated activation time:
// expiry_time >= activation_time_estimate + 2 x unbonding_seconds + 7 days.
// Two periods because the attacker can fill all 7 unbonding entries of a
// delegation before the halt; an undelegation by the recovery operator can
// then only start when the first of those entries completes, up to one
// unbonding period after activation, and completes one period later.
const ExpiryMarginSeconds = 7 * 24 * 3600

// MaxReleaseWindowSeconds bounds expiry_time in release builds:
// expiry_time <= activation_time_estimate + 365 days, so a mistyped expiry
// cannot keep the listed wallets locked past a one-year recovery window.
const MaxReleaseWindowSeconds = 365 * 24 * 3600

// The release estimate band is a sanity check around the roughly six-second
// block time of columbus-5. Use measured mainnet headers for releases.
// MinReleaseUnbondingSeconds is the columbus-5 staking unbonding_time.
const (
	MinMillisPerBlock          = 1000
	MaxMillisPerBlock          = 15000
	MinReleaseUnbondingSeconds = 21 * 24 * 3600
)

type Config struct {
	contractChecksums map[string]string
	recoveries        map[string][]byte
	feePayers         map[string]struct{}
	activationHeight  int64
	expiryTime        int64
}

func (c *Config) isListed(addr []byte) bool {
	_, ok := c.recoveries[string(addr)]
	return ok
}

func (c *Config) isRecovery(wallet, destination []byte) bool {
	recovery, ok := c.recoveries[string(wallet)]
	return ok && bytes.Equal(recovery, destination)
}

func (c *Config) isFeePayer(addr []byte) bool {
	_, ok := c.feePayers[string(addr)]
	return ok
}

// AccountPrefix is the columbus-5 account address prefix.
const AccountPrefix = "terra"

// knownTestAddresses holds the account payloads of seeded local fixtures.
var knownTestAddresses = [...]string{
	"005cb985744c8e942cabd289bcf26355fa6aa688",
	"09d95837cf03188f47ce5dd19e7538f5eea7f134",
	"0e1f28706776bdb142f1666b6c799eb4790b7f6b",
	"1f463461b8b1ad48923b4cfb2e1d0707fa207e2e",
	"287fe830f476357b8e651ad1c884ba2604d72574",
	"4c296ad0cdfa09e7b216ff528272e2c6e02bba90",
	"4f402fe865a38fb23c63791fb3d09a1253d98273",
	"63e2c83cc36d801d89507c1547954d162d9036e5",
	"70b43345ec93d7a20cfd857a61b622907f33db02",
	"788194748c99d5ee630cd1043b99d72c00abd641",
	"7c1cd038be9ae6c7b851bef3c923a6be3138a3c8",
	"93e2cfd5f74fc316026e750ba02dec304bd1884e",
	"976cfa78feef947fd616650ec7d49da96e64fe29",
	"987fe3cbfff94deb1ba8890952b0dd5c92b32a57",
	"af55877c5089af6e9204d48a720558d251319dc6",
	"b0e41fd8d5ee1d6c4bfea7389ea4e5e4181be9ef",
	"b41a8b1af2c2c6830c5afb951524aa483d01c6e1",
	"d4f440532770abec11df7e4525287533a84205de",
	"e34dee9f92463572d00b2e02668f1caae93b08f0",
	"ee7142e53616c29bb1b86053c32ecfee35271ecc",
	"f3a337c69ac3f9ef4a58e4c502499d2d8da54ffd",
	"feacc65a7ca0e8f33abc5d6e09b05ed1e1f351b7",
}

const MainnetChainID = "columbus-5"

const releasePlaceholder = "SET_BEFORE_TAG"

type params struct {
	ContractChecksums map[string]string `json:"contract_checksums"`
	Enabled           bool              `json:"enabled"`
	RecoveryAddress   string            `json:"recovery_address"`
	RecoveryAddresses map[string]string `json:"recovery_addresses"`
	FeePayers         []string          `json:"fee_payers"`
	ActivationHeight  int64             `json:"activation_height"`
	ExpiryTime        int64             `json:"expiry_time"`
	// ActivationTimeEstimate is the expected block time (unix seconds) of the
	// activation height; UnbondingSeconds is the chain's live staking
	// unbonding_time. Release builds require
	// expiry_time >= activation_time_estimate + 2 x unbonding_seconds + 7 days
	// (see ExpiryMarginSeconds).
	//
	// EstimateRefHeight and EstimateRefTime are a real mainnet block height
	// and its block time (unix seconds) taken when the config is built.
	// Release builds require activation_height > estimate_ref_height and the
	// implied block time (activation_time_estimate - estimate_ref_time) /
	// (activation_height - estimate_ref_height) within [MinMillisPerBlock,
	// MaxMillisPerBlock], which cross-checks the activation height against
	// the time estimate.
	//
	// Estimate method (at release time): take the latest block (height h0,
	// time t0; these are estimate_ref_height and estimate_ref_time) and the
	// block 10000 heights earlier (time t1) from a node; average block time
	// b = (t0 - t1) / 10000; estimate = t0 + (H - h0) * b rounded up to the
	// hour, where H is the activation height. Use the later of this and the
	// planned halt time. The 7 day margin absorbs block time drift and a slow
	// restart at the halt.
	ActivationTimeEstimate int64  `json:"activation_time_estimate"`
	UnbondingSeconds       int64  `json:"unbonding_seconds"`
	EstimateRefHeight      int64  `json:"estimate_ref_height"`
	EstimateRefTime        int64  `json:"estimate_ref_time"`
	ListSHA256             string `json:"list_sha256"`
	ListCount              int    `json:"list_count"`
	TestValues             bool   `json:"test_values"`
}

var paramKeys = [...]string{"contract_checksums", "enabled", "recovery_address", "recovery_addresses", "fee_payers", "activation_height", "expiry_time", "activation_time_estimate", "unbonding_seconds", "estimate_ref_height", "estimate_ref_time", "list_sha256", "list_count", "test_values"}

// decodeParams checks case-sensitive field names, duplicate keys, value
// types and trailing data before decoding an embedded manifest.
func decodeParams(b []byte, p *params) error {
	v, err := strictJSON(b)
	if err != nil {
		return err
	}
	top, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("params must be a JSON object")
	}
	for _, key := range slices.Sorted(maps.Keys(top)) {
		if !slices.Contains(paramKeys[:], key) {
			return fmt.Errorf("unknown key %q", key)
		}
	}

	return json.Unmarshal(b, p)
}

func parseParams(b []byte) (params, error) {
	var p params
	err := decodeParams(b, &p)
	return p, err
}

type inMemoryTestAppOptions struct {
	servertypes.AppOptions
}

// InMemoryTestAppOptions preserves upstream behavior in integration fixtures
// that use the mainnet chain ID. The node CLI uses its own app options type.
func InMemoryTestAppOptions(options servertypes.AppOptions) servertypes.AppOptions {
	return inMemoryTestAppOptions{AppOptions: options}
}

// ConfigForApp loads the recovery manifest for a node or integration fixture.
func ConfigForApp(chainID string, ac address.Codec, blocked map[string]bool, logger log.Logger, options servertypes.AppOptions) *Config {
	if _, inMemoryTestApp := options.(inMemoryTestAppOptions); inMemoryTestApp && chainID == MainnetChainID {
		return nil
	}
	return MustConfig(chainID, ac, blocked, logger)
}

// MustConfig loads the selected manifest and logs its release identifiers.
// It returns nil on a chain with no selected manifest and panics if the
// selected manifest is invalid. The blocked map includes all module accounts.
func MustConfig(chainID string, ac address.Codec, blocked map[string]bool, logger log.Logger) *Config {
	listed, paramsJSON, test := listedFile, paramsFile, false
	if chainID != MainnetChainID {
		if overrideList, overrideParams, ok := testConfigOverride(); ok {
			listed, paramsJSON, test = overrideList, overrideParams, true
		} else {
			return nil
		}
	}
	cfg, p, err := loadConfig(listed, paramsJSON, ac, blocked, test)
	if err != nil {
		panic("recovery lock config: " + err.Error())
	}
	mode := "release"
	if test {
		mode = "test"
	}
	paramsSum := fmt.Sprintf("%x", sha256.Sum256(paramsJSON))
	if logger != nil {
		expiry := cfg.expiryTime
		logger.Info("recovery lock config",
			"mode", mode,
			"activation_height", cfg.activationHeight,
			"expiry_time", expiry,
			"expiry_utc", time.Unix(expiry, 0).UTC().Format(time.RFC3339),
			"recovery_count", len(cfg.recoveries),
			"params_sha256", paramsSum,
			"fee_payers", len(cfg.feePayers),
			"list_count", p.ListCount,
			"list_sha256", strings.ToLower(p.ListSHA256),
		)
	}
	return cfg
}

// ValidateReleaseManifest checks the embedded mainnet configuration for packaging.
func ValidateReleaseManifest(ac address.Codec, blocked map[string]bool) error {
	_, _, err := loadConfig(listedFile, paramsFile, ac, blocked, false)
	return err
}

func loadConfig(listed, paramsJSON []byte, ac address.Codec, blocked map[string]bool, test bool) (*Config, params, error) {
	if bytes.Contains(paramsJSON, []byte(`"SET_BEFORE_TAG"`)) {
		return nil, params{}, fmt.Errorf("%s timing fields must be set", releasePlaceholder)
	}
	cfg, p, err := parseConfig(listed, paramsJSON, ac, blocked, test)
	if err == nil && cfg == nil {
		err = fmt.Errorf("the selected manifest must be enabled")
	}
	return cfg, p, err
}

// checkEstimate cross-checks the activation height against the activation
// time estimate (release builds).
func checkEstimate(p params) error {
	if p.EstimateRefHeight <= 0 || p.EstimateRefTime <= 0 {
		return fmt.Errorf("estimate_ref_height and estimate_ref_time are required")
	}
	if p.ActivationHeight <= p.EstimateRefHeight {
		return fmt.Errorf("activation_height %d must be above estimate_ref_height %d", p.ActivationHeight, p.EstimateRefHeight)
	}
	if p.ActivationTimeEstimate <= p.EstimateRefTime {
		return fmt.Errorf("activation_time_estimate must be later than estimate_ref_time")
	}
	dh := p.ActivationHeight - p.EstimateRefHeight
	dt := p.ActivationTimeEstimate - p.EstimateRefTime
	// bounds keep the products below 2^63
	const limit = int64(1) << 40
	if dt >= limit || dh >= limit {
		return fmt.Errorf("activation_time_estimate %d is not plausible after estimate_ref_time %d", p.ActivationTimeEstimate, p.EstimateRefTime)
	}
	if dt*1000 < MinMillisPerBlock*dh || dt*1000 > MaxMillisPerBlock*dh {
		return fmt.Errorf("implied block time %d ms ((activation_time_estimate - estimate_ref_time) / (activation_height - estimate_ref_height)) is outside %d to %d ms",
			dt*1000/dh, MinMillisPerBlock, MaxMillisPerBlock)
	}
	return nil
}

// parseConfig returns a nil Config without error for a valid disabled
// configuration.
func parseConfig(listed, paramsJSON []byte, ac address.Codec, blocked map[string]bool, test bool) (*Config, params, error) {
	p, err := parseParams(paramsJSON)
	if err != nil {
		return nil, p, fmt.Errorf("params: %w", err)
	}
	if !p.Enabled {
		return nil, p, checkDisabled(listed, p)
	}
	cfg, err := build(listed, p, ac, blocked, test)
	return cfg, p, err
}

// checkDisabled refuses a disabled configuration that carries data, so a real
// list with "enabled" left false fails at startup instead of running unlocked.
func checkDisabled(listed []byte, p params) error {
	if p.ContractChecksums != nil || p.RecoveryAddress != "" || p.RecoveryAddresses != nil || p.FeePayers != nil || p.ActivationHeight != 0 || p.ExpiryTime != 0 || p.ActivationTimeEstimate != 0 || p.UnbondingSeconds != 0 || p.EstimateRefHeight != 0 || p.EstimateRefTime != 0 || p.ListSHA256 != "" || p.ListCount != 0 || p.TestValues {
		return fmt.Errorf(`params.json sets fields while "enabled" is false`)
	}
	for _, line := range strings.Split(string(listed), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return fmt.Errorf(`listed.txt has entries while "enabled" is false`)
		}
	}
	return nil
}

func build(listed []byte, p params, ac address.Codec, blocked map[string]bool, test bool) (*Config, error) {
	if p.ActivationHeight <= 0 || p.ExpiryTime <= 0 {
		return nil, fmt.Errorf("activation height and expiry time must be positive")
	}
	if len(p.FeePayers) == 0 || len(p.FeePayers) > 16 {
		return nil, fmt.Errorf("need 1 to 16 fee payers")
	}

	if !test {
		if p.TestValues {
			return nil, fmt.Errorf("test values outside a recoverylock_test build")
		}
		if len(p.FeePayers) < MinReleaseFeePayers {
			return nil, fmt.Errorf("release builds need at least %d fee payers, got %d", MinReleaseFeePayers, len(p.FeePayers))
		}
		if p.ActivationTimeEstimate <= 0 {
			return nil, fmt.Errorf("activation_time_estimate is required")
		}
		if p.UnbondingSeconds < MinReleaseUnbondingSeconds {
			return nil, fmt.Errorf("unbonding_seconds %d is below the mainnet unbonding time %d", p.UnbondingSeconds, MinReleaseUnbondingSeconds)
		}
		if p.UnbondingSeconds > 365*24*3600 {
			return nil, fmt.Errorf("unbonding_seconds %d is not plausible", p.UnbondingSeconds)
		}
		if err := checkEstimate(p); err != nil {
			return nil, err
		}
		if p.ExpiryTime-p.ActivationTimeEstimate < 2*p.UnbondingSeconds+ExpiryMarginSeconds {
			return nil, fmt.Errorf("expiry_time must allow two unbonding periods and seven days after the activation estimate")
		}
		if p.ExpiryTime-p.ActivationTimeEstimate > MaxReleaseWindowSeconds {
			return nil, fmt.Errorf("expiry_time must be at most one year after the activation estimate")
		}
	}
	if err := checkListHash("listed.txt", listed, p.ListSHA256); err != nil {
		return nil, err
	}
	decode := walletDecoder(ac, blocked, test)
	contractChecksums := make(map[string]string, len(p.ContractChecksums))
	for _, checksum := range slices.Sorted(maps.Keys(p.ContractChecksums)) {
		raw, err := hex.DecodeString(checksum)
		if err != nil || len(raw) != sha256.Size || checksum != strings.ToLower(checksum) {
			return nil, fmt.Errorf("invalid contract checksum %q", checksum)
		}
		kind := p.ContractChecksums[checksum]
		if _, position := exitKinds[kind]; !position && kind != contractCW20 && kind != contractCW721 {
			return nil, fmt.Errorf("unknown contract kind %q", kind)
		}
		contractChecksums[checksum] = kind
	}
	cfg := &Config{
		contractChecksums: contractChecksums,
		recoveries:        make(map[string][]byte),
		feePayers:         make(map[string]struct{}, len(p.FeePayers)),
		activationHeight:  p.ActivationHeight,
		expiryTime:        p.ExpiryTime,
	}
	lines := strings.Split(string(listed), "\n")
	wallets := make([][]byte, 0, len(lines))
	listedKeys := make(map[string]struct{}, len(lines))
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		wallet, err := decode(fmt.Sprintf("list line %d", i+1), line)
		if err != nil {
			return nil, err
		}
		if _, duplicate := listedKeys[string(wallet)]; duplicate {
			return nil, fmt.Errorf("duplicate listed wallet on line %d", i+1)
		}
		listedKeys[string(wallet)] = struct{}{}
		wallets = append(wallets, wallet)
	}
	if len(wallets) == 0 || len(wallets) != p.ListCount {
		return nil, fmt.Errorf("listed.txt has %d wallets, expected a nonempty list of %d", len(wallets), p.ListCount)
	}
	if (p.RecoveryAddress == "") == (len(p.RecoveryAddresses) == 0) || (p.RecoveryAddress == "" && len(p.RecoveryAddresses) != len(wallets)) {
		return nil, fmt.Errorf("specify one recovery address or one recovery address per listed wallet")
	}
	recoveryKeys := make(map[string]struct{})
	for _, wallet := range wallets {
		canonical, err := ac.BytesToString(wallet)
		if err != nil {
			return nil, err
		}
		destination := p.RecoveryAddress
		if destination == "" {
			destination = p.RecoveryAddresses[canonical]
		}
		recovery, err := decode("recovery address for "+canonical, destination)
		if err != nil {
			return nil, err
		}
		if _, listed := listedKeys[string(recovery)]; listed {
			return nil, fmt.Errorf("a recovery address cannot be a listed wallet")
		}
		cfg.recoveries[string(wallet)] = recovery
		recoveryKeys[string(recovery)] = struct{}{}
	}
	for i, value := range p.FeePayers {
		payer, err := decode(fmt.Sprintf("fee payer %d", i), value)
		if err != nil {
			return nil, err
		}
		key := string(payer)
		_, recovery := recoveryKeys[key]
		if cfg.isListed(payer) || recovery || cfg.isFeePayer(payer) {
			return nil, fmt.Errorf("fee payer %d overlaps a listed wallet, recovery address or another fee payer", i)
		}
		cfg.feePayers[key] = struct{}{}
	}
	return cfg, nil
}

func checkListHash(name string, data []byte, expected string) error {
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, expected) {
		return fmt.Errorf("%s sha256 %s does not match params %s", name, got, expected)
	}
	return nil
}

func walletDecoder(ac address.Codec, blocked map[string]bool, test bool) func(string, string) ([]byte, error) {
	return func(what, s string) ([]byte, error) {
		if !strings.HasPrefix(s, AccountPrefix+"1") {
			return nil, fmt.Errorf("%s must use the %s prefix", what, AccountPrefix)
		}
		b, err := ac.StringToBytes(s)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %w", what, s, err)
		}
		if len(b) != 20 {
			return nil, fmt.Errorf("%s %q has %d bytes, want 20", what, s, len(b))
		}
		if !test && slices.Contains(knownTestAddresses[:], hex.EncodeToString(b)) {
			return nil, fmt.Errorf("%s %q is a known test address", what, s)
		}
		canon, err := ac.BytesToString(b)
		if err != nil {
			return nil, err
		}
		if _, isBlocked := blocked[canon]; isBlocked {
			return nil, fmt.Errorf("%s %q is a module account or blocked address", what, s)
		}
		return b, nil
	}
}
