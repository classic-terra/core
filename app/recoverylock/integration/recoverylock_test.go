//go:build recoverylock_test

package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	coreaddress "cosmossdk.io/core/address"
	sdkmath "cosmossdk.io/math"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	terraapp "github.com/classic-terra/core/v4/app"
	"github.com/classic-terra/core/v4/app/recoverylock"
	apptesting "github.com/classic-terra/core/v4/app/testing"
	custompost "github.com/classic-terra/core/v4/custom/auth/post"
	core "github.com/classic-terra/core/v4/types"
	dyncommtypes "github.com/classic-terra/core/v4/x/dyncomm/types"
	markettypes "github.com/classic-terra/core/v4/x/market/types"
	oracletypes "github.com/classic-terra/core/v4/x/oracle/types"
	taxtypes "github.com/classic-terra/core/v4/x/tax/types"
	treasurytypes "github.com/classic-terra/core/v4/x/treasury/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	transfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"github.com/stretchr/testify/require"
)

const (
	lockHeight  = 20
	lockChainID = "lockdev-1"
)

// useLockTestConfig enables the lock with the test values in
// ../testdata for apps and configs built during the test.
func useLockTestConfig(t testing.TB) {
	t.Helper()
	listed, err := os.ReadFile("../testdata/listed.txt")
	require.NoError(t, err)
	params, err := os.ReadFile("../testdata/params.json")
	require.NoError(t, err)
	t.Cleanup(recoverylock.UseTestConfig(listed, params))
}

func placeholderKey(seed string) *secp256k1.PrivKey {
	digest := sha256.Sum256([]byte(seed))
	return &secp256k1.PrivKey{Key: digest[:]}
}

func placeholderAddress(seed string) sdk.AccAddress {
	return sdk.AccAddress(placeholderKey(seed).PubKey().Address())
}

type withdrawStore struct {
	addr           sdk.AccAddress
	reads, deletes int
}

func (d *withdrawStore) GetDelegatorWithdrawAddr(_ context.Context, wallet sdk.AccAddress) (sdk.AccAddress, error) {
	d.reads++
	if d.addr == nil {
		return wallet, nil
	}
	return d.addr, nil
}

func (d *withdrawStore) DeleteDelegatorWithdrawAddr(_ context.Context, _, _ sdk.AccAddress) error {
	d.deletes++
	d.addr = nil
	return nil
}

type lockFixture struct {
	lock                           *recoverylock.Lock
	txConfig                       client.TxConfig
	ctx                            sdk.Context
	withdraw                       *withdrawStore
	wallet, recovery, payer, other sdk.AccAddress
	ac                             coreaddress.Codec
}

// setTerraPrefixes sets the Terra bech32 prefixes like terrad does at start;
// the signing address codecs read them when the encoding config is built.
func setTerraPrefixes() {
	cfg := sdk.GetConfig()
	cfg.SetBech32PrefixForAccount(core.Bech32PrefixAccAddr, core.Bech32PrefixAccPub)
	cfg.SetBech32PrefixForValidator(core.Bech32PrefixValAddr, core.Bech32PrefixValPub)
	cfg.SetBech32PrefixForConsensusNode(core.Bech32PrefixConsAddr, core.Bech32PrefixConsPub)
}

type fixtureContractCodes struct{ checksum []byte }

func (fixtureContractCodes) GetContractInfo(context.Context, sdk.AccAddress) *wasmtypes.ContractInfo {
	return &wasmtypes.ContractInfo{CodeID: 1}
}

func (c fixtureContractCodes) GetCodeInfo(context.Context, uint64) *wasmtypes.CodeInfo {
	if c.checksum != nil {
		return &wasmtypes.CodeInfo{CodeHash: c.checksum}
	}
	codeHash := sha256.Sum256([]byte("cw20"))
	return &wasmtypes.CodeInfo{CodeHash: codeHash[:]}
}

func newLockFixture(t *testing.T) lockFixture {
	t.Helper()
	setTerraPrefixes()
	enc := terraapp.MakeEncodingConfig()
	ac := address.NewBech32Codec(core.Bech32PrefixAccAddr)
	useLockTestConfig(t)
	cfg := recoverylock.MustConfig("lockdev-1", ac, nil, nil)
	withdraw := &withdrawStore{}
	lock := recoverylock.New(cfg, enc.Marshaler, ac, withdraw, nil, func() int64 { return lockHeight - 1 })
	lock.SetContractCodes(fixtureContractCodes{})
	return lockFixture{
		lock:     lock,
		txConfig: enc.TxConfig,
		ctx:      sdk.Context{}.WithContext(context.Background()).WithBlockHeight(lockHeight).WithBlockTime(time.Unix(1_750_000_000, 0)),
		withdraw: withdraw,
		wallet:   placeholderAddress("recoverylock-test-listed-0"),
		recovery: placeholderAddress("recoverylock-test-recovery"),
		payer:    placeholderAddress("recoverylock-test-fee-payer-0"),
		other:    placeholderAddress("recoverylock-unlisted"),
		ac:       ac,
	}
}

func (f lockFixture) acc(t *testing.T, a sdk.AccAddress) string {
	t.Helper()
	s, err := f.ac.BytesToString(a)
	require.NoError(t, err)
	return s
}

func luna(amount int64) sdk.Coins {
	return sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, amount))
}

func (f lockFixture) tx(t *testing.T, payer, granter sdk.AccAddress, amt int64, msgs ...sdk.Msg) sdk.Tx {
	t.Helper()
	b := f.txConfig.NewTxBuilder()
	require.NoError(t, b.SetMsgs(msgs...))
	if payer != nil {
		b.SetFeePayer(payer)
	}
	if granter != nil {
		b.SetFeeGranter(granter)
	}
	b.SetFeeAmount(luna(amt))
	return b.GetTx()
}

func (f lockFixture) ante(t *testing.T, ctx sdk.Context, tx sdk.Tx) error {
	t.Helper()
	called := false
	_, err := (recoverylock.Decorator{L: f.lock}).AnteHandle(ctx, tx, false,
		func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
			called = true
			return ctx, nil
		})
	require.Equal(t, err == nil, called)
	return err
}

// TestRecoveryLockEveryRegisteredMsg builds every sdk.Msg implementation in
// the Terra Classic interface registry with all top-level string fields set
// to the listed wallet (account form, or validator operator form when the
// signer is an operator) and checks that the ante decorator refuses it,
// except the messages whose rule accepts this construction. Messages
// whose signer cannot be derived from top-level string fields are listed
// explicitly, so a new message type in the registry fails this test until it
// is classified.
func TestRecoveryLockEveryRegisteredMsg(t *testing.T) {
	f := newLockFixture(t)
	enc := terraapp.MakeEncodingConfig()
	w := f.acc(t, f.wallet)
	valoper, err := address.NewBech32Codec(core.Bech32PrefixValAddr).BytesToString(f.wallet)
	require.NoError(t, err)
	allowedThisShape := map[string]bool{
		"/cosmos.authz.v1beta1.MsgRevoke":                             true,
		"/cosmos.distribution.v1beta1.MsgSetWithdrawAddress":          true, // to the wallet itself
		"/cosmos.distribution.v1beta1.MsgWithdrawDelegatorReward":     true,
		"/cosmos.distribution.v1beta1.MsgWithdrawValidatorCommission": true,
		"/cosmos.staking.v1beta1.MsgUndelegate":                       true,
	}
	// Signer in a nested field: covered in TestRecoveryLockBlockedNested.
	// The others have no cosmos.msg.v1.signer annotation: GetMsgV1Signers
	// fails for them, so no transaction can carry them (wasmd contract-only
	// IBC messages and the legacy Terra wasm types kept for decoding).
	expectedUnderived := map[string]bool{
		"/cosmos.bank.v1beta1.MsgMultiSend":          true,
		"/cosmwasm.wasm.v1.MsgIBCCloseChannel":       true,
		"/cosmwasm.wasm.v1.MsgIBCSend":               true,
		"/terra.wasm.v1beta1.MsgClearContractAdmin":  true,
		"/terra.wasm.v1beta1.MsgExecuteContract":     true,
		"/terra.wasm.v1beta1.MsgInstantiateContract": true,
		"/terra.wasm.v1beta1.MsgMigrateCode":         true,
		"/terra.wasm.v1beta1.MsgMigrateContract":     true,
		"/terra.wasm.v1beta1.MsgStoreCode":           true,
		"/terra.wasm.v1beta1.MsgUpdateContractAdmin": true,
	}
	var underived []string
	urls := enc.InterfaceRegistry.ListImplementations(sdk.MsgInterfaceProtoName)
	sort.Strings(urls)
	require.Greater(t, len(urls), 80)
	for _, url := range urls {
		var built sdk.Msg
		for _, value := range []string{w, valoper} {
			msg, err := enc.InterfaceRegistry.Resolve(url)
			require.NoError(t, err)
			setStrings(reflect.ValueOf(msg), value)
			signers, _, err := enc.Marshaler.GetMsgV1Signers(msg)
			if err != nil {
				continue
			}
			for _, s := range signers {
				if sdk.AccAddress(s).Equals(f.wallet) {
					built = msg
				}
			}
			if built != nil {
				break
			}
		}
		if built == nil {
			underived = append(underived, url)
			continue
		}
		t.Run(url, func(t *testing.T) {
			err := f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, built))
			if allowedThisShape[url] {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, recoverylock.ErrLocked)
		})
	}
	var unclassified []string
	for _, url := range underived {
		if !expectedUnderived[url] {
			unclassified = append(unclassified, url)
		}
	}
	require.Empty(t, unclassified, "signer not derived from top-level strings: classify these")
	for _, url := range slices.Sorted(maps.Keys(expectedUnderived)) {
		if url == "/cosmos.bank.v1beta1.MsgMultiSend" {
			continue
		}
		msg, err := enc.InterfaceRegistry.Resolve(url)
		require.NoError(t, err)
		_, _, err = enc.Marshaler.GetMsgV1Signers(msg)
		require.Error(t, err, "%s has signers now: classify it", url)
	}
	t.Logf("registered sdk.Msg types: %d, refused or allowed by shape: %d, nested signer: %v", len(urls), len(urls)-len(underived), underived)
}

func setStrings(v reflect.Value, value string) {
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		if field.Kind() == reflect.String && field.CanSet() {
			field.SetString(value)
		}
	}
}

func TestRecoveryLockBlockedNested(t *testing.T) {
	f := newLockFixture(t)
	w, o, r := f.acc(t, f.wallet), f.acc(t, f.other), f.acc(t, f.recovery)
	for _, msg := range []sdk.Msg{
		&banktypes.MsgSend{FromAddress: w, ToAddress: o, Amount: luna(1)},
		&banktypes.MsgMultiSend{Inputs: []banktypes.Input{{Address: w, Coins: luna(2)}}, Outputs: []banktypes.Output{{Address: r, Coins: luna(1)}, {Address: o, Coins: luna(1)}}},
		&distrtypes.MsgSetWithdrawAddress{DelegatorAddress: w, WithdrawAddress: o},
		&markettypes.MsgSwapSend{FromAddress: w, ToAddress: r, OfferCoin: sdk.NewInt64Coin(core.MicroLunaDenom, 1), AskDenom: core.MicroUSDDenom},
		&markettypes.MsgSwap{Trader: w, OfferCoin: sdk.NewInt64Coin(core.MicroLunaDenom, 1), AskDenom: core.MicroUSDDenom},
		&transfertypes.MsgTransfer{Sender: w, Receiver: r, Token: sdk.NewInt64Coin(core.MicroLunaDenom, 1)},
		&wasmtypes.MsgInstantiateContract{Sender: w, Funds: luna(1)},
	} {
		require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, msg)), recoverylock.ErrLocked, "%T", msg)
	}
}

func TestRecoveryLockAllowedPaths(t *testing.T) {
	f := newLockFixture(t)
	w, r, o := f.acc(t, f.wallet), f.acc(t, f.recovery), f.acc(t, f.other)
	validator, err := address.NewBech32Codec(core.Bech32PrefixValAddr).BytesToString(f.wallet)
	require.NoError(t, err)
	allowed := []sdk.Msg{
		&banktypes.MsgSend{FromAddress: w, ToAddress: r, Amount: luna(2)},
		&banktypes.MsgSend{FromAddress: w, ToAddress: r, Amount: sdk.NewCoins(sdk.NewInt64Coin(core.MicroUSDDenom, 2), sdk.NewInt64Coin("ibc/0471F1C4E7AFD3F07702BEF6DC365268D64570F7C1FDC98EA6098DD6DE59817B", 2))},
		&banktypes.MsgMultiSend{Inputs: []banktypes.Input{{Address: w, Coins: luna(2)}}, Outputs: []banktypes.Output{{Address: r, Coins: luna(2)}}},
		&distrtypes.MsgSetWithdrawAddress{DelegatorAddress: w, WithdrawAddress: w},
		&distrtypes.MsgSetWithdrawAddress{DelegatorAddress: w, WithdrawAddress: r},
	}
	for _, msg := range allowed {
		require.NoError(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, msg)), "%T", msg)
	}
	for _, msg := range []sdk.Msg{
		&stakingtypes.MsgUndelegate{DelegatorAddress: w, ValidatorAddress: validator, Amount: sdk.NewInt64Coin(core.MicroLunaDenom, 2)},
		&distrtypes.MsgWithdrawDelegatorReward{DelegatorAddress: w, ValidatorAddress: validator},
		&distrtypes.MsgWithdrawValidatorCommission{ValidatorAddress: validator},
	} {
		tx := f.tx(t, f.payer, nil, 1, msg)
		for _, dest := range []sdk.AccAddress{f.wallet, f.recovery} {
			f.withdraw.addr = dest
			require.NoError(t, f.ante(t, f.ctx, tx), "%T", msg)
		}
		f.withdraw.addr = f.other
		require.ErrorIs(t, f.ante(t, f.ctx, tx), recoverylock.ErrLocked, "%T", msg)
		f.withdraw.addr = nil
	}
	for _, tc := range []struct{ kind, body string }{
		{"cw20", fmt.Sprintf(`{"transfer":{"recipient":%q,"amount":"1"}}`, r)},
		{"cw721", fmt.Sprintf(`{"transfer_nft":{"recipient":%q,"token_id":"1"}}`, r)},
		{"cw20", fmt.Sprintf(`{"decrease_allowance":{"spender":%q,"amount":"1"}}`, o)},
		{"cw721", fmt.Sprintf(`{"revoke":{"spender":%q,"token_id":"1"}}`, o)},
		{"cw721", fmt.Sprintf(`{"revoke_all":{"operator":%q}}`, o)},
	} {
		sum := sha256.Sum256([]byte(tc.kind))
		f.lock.SetContractCodes(fixtureContractCodes{checksum: sum[:]})
		msg := &wasmtypes.MsgExecuteContract{Sender: w, Contract: o, Msg: []byte(tc.body)}
		require.NoError(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, msg)))
		msg.Funds = luna(1)
		require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, msg)), recoverylock.ErrLocked)
	}
	f.lock.SetContractCodes(fixtureContractCodes{})

	for _, body := range []string{
		fmt.Sprintf(`{"transfer":{"recipient":%q,"amount":"1"}}`, o),
		fmt.Sprintf(`{"transfer_nft":{"recipient":%q,"token_id":"1"}}`, o),
		fmt.Sprintf(`{"transfer":{"recipient":%q,"recipient":%q,"amount":"1"}}`, o, r),
		fmt.Sprintf(`{"transfer":{"recipient":%q,"amount":1}}`, r),
		fmt.Sprintf(`{"decrease_allowance":{"spender":%q,"amount":"1","expires":{}}}`, o),
		`{"increase_allowance":{}}`, `{"send":{}}`, `{"burn":{"amount":"1"}}`, `{"send_nft":{}}`,
		`{"revoke_all":{}} {}`,
	} {
		msg := &wasmtypes.MsgExecuteContract{Sender: w, Contract: o, Msg: []byte(body)}
		require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, msg)), recoverylock.ErrLocked)
	}
}

type testRouter struct{}

func (testRouter) Handler(sdk.Msg) baseapp.MsgServiceHandler {
	return func(sdk.Context, sdk.Msg) (*sdk.Result, error) { return &sdk.Result{}, nil }
}

func (r testRouter) HandlerByTypeURL(string) baseapp.MsgServiceHandler { return r.Handler(nil) }

func TestRecoveryLockFeesWindowAndDispatch(t *testing.T) {
	f := newLockFixture(t)
	w, r, o := f.acc(t, f.wallet), f.acc(t, f.recovery), f.acc(t, f.other)
	bad := &banktypes.MsgSend{FromAddress: w, ToAddress: o, Amount: luna(2)}
	good := &banktypes.MsgSend{FromAddress: w, ToAddress: r, Amount: luna(2)}
	ordinary := &banktypes.MsgSend{FromAddress: o, ToAddress: w, Amount: luna(2)}
	for _, tx := range []sdk.Tx{
		f.tx(t, nil, nil, 1, good),
		f.tx(t, f.other, nil, 1, good),
		f.tx(t, f.payer, nil, 0, good),
		f.tx(t, f.payer, f.other, 1, good),
		f.tx(t, f.payer, f.payer, 1, good),
		f.tx(t, f.other, f.wallet, 1, ordinary),
		f.tx(t, f.wallet, nil, 1, ordinary),
		f.tx(t, f.payer, nil, 1, ordinary, bad),
	} {
		require.ErrorIs(t, f.ante(t, f.ctx, tx), recoverylock.ErrLocked)
	}
	require.NoError(t, f.ante(t, f.ctx, f.tx(t, nil, f.other, 1, ordinary)))
	tx := f.tx(t, nil, nil, 1, bad)
	before := f.ctx.WithBlockHeight(lockHeight - 1)
	require.NoError(t, f.ante(t, before, tx))
	require.ErrorIs(t, f.ante(t, f.ctx, tx), recoverylock.ErrLocked)
	require.NoError(t, f.ante(t, f.ctx.WithBlockTime(time.Unix(4102444800, 0)), tx))
	require.ErrorIs(t, f.ante(t, before.WithIsCheckTx(true), tx), recoverylock.ErrLocked)
	restart := f.ctx.WithBlockHeight(0).WithBlockTime(time.Time{}).WithIsCheckTx(true)
	require.ErrorIs(t, f.ante(t, restart, tx), recoverylock.ErrLocked)

	wrap := func(msg sdk.Msg) sdk.Msg {
		exec := authz.NewMsgExec(f.other, []sdk.Msg{msg})
		return &exec
	}
	nestedGood, nestedBad := wrap(wrap(good)), wrap(wrap(bad))
	require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, nestedGood)), recoverylock.ErrLocked)
	require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, nil, nil, 1, nestedGood)), recoverylock.ErrLocked)
	require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, f.payer, nil, 1, nestedBad)), recoverylock.ErrLocked)
	router := recoverylock.Router{Inner: testRouter{}, L: f.lock}
	_, err := router.Handler(nestedGood)(f.ctx, nestedGood)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	_, err = router.HandlerByTypeURL(sdk.MsgTypeURL(good))(f.ctx, good)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	_, err = router.Handler(ordinary)(f.ctx, ordinary)
	require.NoError(t, err)
	_, err = router.Handler(good)(before, good)
	require.NoError(t, err)
	unlistedNested := sdk.Msg(ordinary)
	for i := 0; i < recoverylock.MaxDepth; i++ {
		unlistedNested = wrap(unlistedNested)
	}
	require.NoError(t, f.ante(t, f.ctx, f.tx(t, nil, nil, 1, unlistedNested)))
	require.ErrorIs(t, f.ante(t, f.ctx, f.tx(t, nil, nil, 1, wrap(unlistedNested))), recoverylock.ErrLocked)
}

func TestRecoveryLockStakingHooks(t *testing.T) {
	f := newLockFixture(t)
	hooks := recoverylock.StakingHooks{L: f.lock}
	f.withdraw.addr = f.other
	require.NoError(t, hooks.BeforeDelegationSharesModified(f.ctx.WithBlockHeight(lockHeight-1), f.wallet, nil))
	require.NoError(t, hooks.BeforeDelegationRemoved(f.ctx, f.other, nil))
	require.Zero(t, f.withdraw.reads)
	require.NoError(t, hooks.BeforeDelegationSharesModified(f.ctx, f.wallet, nil))
	require.Equal(t, 1, f.withdraw.deletes)
	f.withdraw.addr = f.recovery
	require.NoError(t, hooks.BeforeDelegationRemoved(f.ctx, f.wallet, nil))
	require.Equal(t, 1, f.withdraw.deletes)
	f.withdraw.addr = f.other
	require.NoError(t, hooks.AfterValidatorRemoved(f.ctx, nil, sdk.ValAddress(f.wallet)))
	require.Equal(t, 2, f.withdraw.deletes)
}

type stakingBankSpy struct {
	stakingtypes.BankKeeper
	delegations int
}

func (b *stakingBankSpy) DelegateCoinsFromAccountToModule(context.Context, sdk.AccAddress, string, sdk.Coins) error {
	b.delegations++
	return nil
}

func TestRecoveryLockStakingBank(t *testing.T) {
	f := newLockFixture(t)
	inner := &stakingBankSpy{}
	bank := recoverylock.StakingBank{L: f.lock, BankKeeper: inner}
	pool := stakingtypes.BondedPoolName
	require.ErrorIs(t, bank.DelegateCoinsFromAccountToModule(f.ctx, f.wallet, pool, luna(1)), recoverylock.ErrLocked)
	require.Zero(t, inner.delegations)
	require.NoError(t, bank.DelegateCoinsFromAccountToModule(f.ctx, f.other, pool, luna(1)))
	require.NoError(t, bank.DelegateCoinsFromAccountToModule(f.ctx.WithBlockHeight(lockHeight-1), f.wallet, pool, luna(1)))
	require.Equal(t, 2, inner.delegations)
}

// lockApp builds a Terra Classic app with the lock test configuration and
// mainnet-like tax parameters (burn tax 1.5 percent, zero gas prices so the
// tests control whether the fee covers the tax).
func lockApp(t *testing.T) (*terraapp.TerraApp, sdk.Context) {
	t.Helper()
	a := apptesting.SetupApp(t, lockChainID)
	require.NotNil(t, a.RecoveryLock)
	ctx := a.NewUncachedContext(false, cmtproto.Header{Height: lockHeight, ChainID: lockChainID, Time: time.Unix(1_750_000_000, 0)})
	taxParams := taxtypes.DefaultParams()
	taxParams.GasPrices = sdk.NewDecCoins()
	taxParams.BurnTaxRate = sdkmath.LegacyNewDecWithPrec(15, 3)
	require.NoError(t, a.TaxKeeper.SetParams(ctx, taxParams))
	bankParams := banktypes.DefaultParams()
	bankParams.DefaultSendEnabled = true
	require.NoError(t, a.BankKeeper.SetParams(ctx, bankParams))
	require.NoError(t, a.AccountKeeper.Params.Set(ctx, authtypes.DefaultParams()))
	require.NoError(t, a.DistrKeeper.Params.Set(ctx, distrtypes.DefaultParams()))
	require.NoError(t, a.DistrKeeper.FeePool.Set(ctx, distrtypes.InitialFeePool()))
	require.NoError(t, a.WasmKeeper.SetParams(ctx, wasmtypes.DefaultParams()))
	a.MarketKeeper.SetParams(ctx, markettypes.DefaultParams())
	a.OracleKeeper.SetParams(ctx, oracletypes.DefaultParams())
	a.TreasuryKeeper.SetParams(ctx, treasurytypes.DefaultParams())
	a.DyncommKeeper.SetParams(ctx, dyncommtypes.DefaultParams())
	stakingParams := stakingtypes.DefaultParams()
	stakingParams.BondDenom = core.MicroLunaDenom
	require.NoError(t, a.StakingKeeper.SetParams(ctx, stakingParams))
	return a, ctx
}

func fund(t testing.TB, a *terraapp.TerraApp, ctx sdk.Context, addr sdk.AccAddress, coins sdk.Coins) {
	t.Helper()
	if a.AccountKeeper.GetAccount(ctx, addr) == nil {
		a.AccountKeeper.SetAccount(ctx, a.AccountKeeper.NewAccountWithAddress(ctx, addr))
	}
	require.NoError(t, a.BankKeeper.MintCoins(ctx, minttypes.ModuleName, coins))
	require.NoError(t, a.BankKeeper.SendCoinsFromModuleToAccount(ctx, minttypes.ModuleName, addr, coins))
}

// run executes a signed transaction like BaseApp: ante, then every message on
// the app's router with the ante context, all in a cache that is written only
// on success. It returns the error of the first failing step.
func run(t testing.TB, a *terraapp.TerraApp, ctx sdk.Context, tx sdk.Tx) error {
	t.Helper()
	cache, write := ctx.CacheContext()
	execCtx, err := a.AnteHandler()(cache, tx, false)
	if err != nil {
		return err
	}
	for _, msg := range tx.GetMsgs() {
		handler := a.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler, "%T", msg)
		if _, err := handler(execCtx, msg); err != nil {
			return err
		}
	}
	post, err := custompost.NewPostHandler(custompost.HandlerOptions{
		DyncommKeeper: a.DyncommKeeper, TaxKeeper: a.TaxKeeper, BankKeeper: a.BankKeeper,
		AccountKeeper: a.AccountKeeper, TreasuryKeeper: a.TreasuryKeeper,
	})
	require.NoError(t, err)
	if _, err := post(execCtx, tx, false, true); err != nil {
		return err
	}
	write()
	return nil
}

func TestRecoveryLockAppSendAndTax(t *testing.T) {
	useLockTestConfig(t)
	a, ctx := lockApp(t)
	walletKey := placeholderKey("recoverylock-test-listed-0")
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	wallet, payer := sdk.AccAddress(walletKey.PubKey().Address()), sdk.AccAddress(payerKey.PubKey().Address())
	recovery, other := placeholderAddress("recoverylock-test-recovery"), placeholderAddress("recoverylock-unlisted")
	ustc := func(n int64) sdk.Coin { return sdk.NewInt64Coin(core.MicroUSDDenom, n) }
	fund(t, a, ctx, wallet, sdk.NewCoins(sdk.NewInt64Coin(core.MicroLunaDenom, 10_000_000), ustc(1_000_000)))
	fund(t, a, ctx, payer, luna(10_000_000))
	bank := a.BankKeeper

	send := func(to sdk.AccAddress, coins sdk.Coins, fee sdk.Coins, keys ...*secp256k1.PrivKey) sdk.Tx {
		msg := &banktypes.MsgSend{FromAddress: wallet.String(), ToAddress: to.String(), Amount: coins}
		return signedTx(t, a, ctx, payer, []sdk.Msg{msg}, fee, keys...)
	}

	// Refused: other destination, no payer signature, own fee.
	require.ErrorIs(t, run(t, a, ctx, send(other, luna(1_000_000), luna(100), walletKey, payerKey)), recoverylock.ErrLocked)
	require.Error(t, run(t, a, ctx, send(recovery, luna(1_000_000), luna(100), walletKey)))
	own := signedTx(t, a, ctx, nil, []sdk.Msg{&banktypes.MsgSend{FromAddress: wallet.String(), ToAddress: recovery.String(), Amount: luna(1)}}, luna(100), walletKey)
	require.ErrorIs(t, run(t, a, ctx, own), recoverylock.ErrLocked)

	// Reverse charge: the fee does not cover the 1.5 percent tax, so x/tax
	// takes it from the sent amount. The lock admits exactly that debit.
	w0, p0 := bank.GetAllBalances(ctx, wallet), bank.GetBalance(ctx, payer, core.MicroLunaDenom)
	require.NoError(t, run(t, a, ctx, send(recovery, luna(1_000_000), luna(100), walletKey, payerKey)))
	require.Equal(t, w0.Sub(luna(1_000_000)...), bank.GetAllBalances(ctx, wallet))
	require.Equal(t, luna(985_000), bank.GetAllBalances(ctx, recovery))
	require.Equal(t, p0.SubAmount(sdkmath.NewInt(100)), bank.GetBalance(ctx, payer, core.MicroLunaDenom))

	// USTC under reverse charge: tax in uusd from the wallet, fee in uluna
	// from the payer.
	require.NoError(t, run(t, a, ctx, send(recovery, sdk.NewCoins(ustc(1_000_000)), luna(100), walletKey, payerKey)))
	require.True(t, bank.GetBalance(ctx, wallet, core.MicroUSDDenom).IsZero())
	require.Equal(t, ustc(985_000), bank.GetBalance(ctx, recovery, core.MicroUSDDenom))

	// Fee covers the tax: the post handler charges the payer, the recovery
	// address receives the full amount.
	r0, p1 := bank.GetBalance(ctx, recovery, core.MicroLunaDenom), bank.GetBalance(ctx, payer, core.MicroLunaDenom)
	require.NoError(t, run(t, a, ctx, send(recovery, luna(1_000_000), luna(15_100), walletKey, payerKey)))
	require.Equal(t, r0.AddAmount(sdkmath.NewInt(1_000_000)), bank.GetBalance(ctx, recovery, core.MicroLunaDenom))
	require.Equal(t, p1.SubAmount(sdkmath.NewInt(15_100)), bank.GetBalance(ctx, payer, core.MicroLunaDenom))

	// The tax exception needs the ante marker, reverse charge and the exact
	// tax amount.
	feeCollector := authtypes.NewModuleAddress(authtypes.FeeCollectorName)
	require.ErrorIs(t, bank.SendCoins(ctx, wallet, feeCollector, luna(15)), recoverylock.ErrLocked)
	require.ErrorIs(t, bank.SendCoins(ctx.WithValue(taxtypes.ContextKeyTaxReverseCharge, true), wallet, feeCollector, luna(15)), recoverylock.ErrLocked)
	marked := send(recovery, luna(1_000), luna(1), walletKey, payerKey)
	execCtx, err := a.AnteHandler()(ctx.WithIsCheckTx(false), marked, false)
	require.NoError(t, err)
	require.Equal(t, true, execCtx.Value(taxtypes.ContextKeyTaxReverseCharge))
	cache, _ := execCtx.CacheContext()
	require.ErrorIs(t, bank.SendCoins(cache, wallet, feeCollector, luna(16)), recoverylock.ErrLocked)
	require.ErrorIs(t, bank.SendCoins(cache, wallet, other, luna(15)), recoverylock.ErrLocked)
	require.NoError(t, bank.SendCoins(cache, wallet, feeCollector, luna(15)))

	// Before activation the wallet acts with its own fee as usual.
	pre := ctx.WithBlockHeight(lockHeight - 1)
	require.NoError(t, run(t, a, pre, signedTx(t, a, pre, nil, []sdk.Msg{&banktypes.MsgSend{FromAddress: wallet.String(), ToAddress: other.String(), Amount: luna(1_000)}}, luna(100), walletKey)))
}

func TestRecoveryLockAppDispatchAndModules(t *testing.T) {
	useLockTestConfig(t)
	a, ctx := lockApp(t)
	wallet, recovery := placeholderAddress("recoverylock-test-listed-0"), placeholderAddress("recoverylock-test-recovery")
	other := placeholderAddress("recoverylock-unlisted")
	fund(t, a, ctx, wallet, luna(10_000_000))
	start := a.BankKeeper.GetAllBalances(ctx, wallet)

	// authz dispatch with a grant made earlier
	msg := &banktypes.MsgSend{FromAddress: wallet.String(), ToAddress: recovery.String(), Amount: luna(2)}
	expiry := ctx.BlockTime().Add(time.Hour)
	require.NoError(t, a.AuthzKeeper.SaveGrant(ctx, other, wallet, authz.NewGenericAuthorization(sdk.MsgTypeURL(msg)), &expiry))
	_, err := a.AuthzKeeper.DispatchActions(ctx, other, []sdk.Msg{msg})
	require.ErrorIs(t, err, recoverylock.ErrLocked)

	// keeper-level debits from the listed wallet
	require.ErrorIs(t, a.BankKeeper.SendCoinsFromAccountToModule(ctx, wallet, markettypes.ModuleName, luna(1)), recoverylock.ErrLocked)
	require.ErrorIs(t, a.BankKeeper.SendCoinsFromAccountToModule(ctx, wallet, authtypes.FeeCollectorName, luna(1)), recoverylock.ErrLocked)
	require.ErrorIs(t, a.BankKeeper.SendCoins(ctx, wallet, other, luna(1)), recoverylock.ErrLocked)
	escrow := transfertypes.GetEscrowAddress(transfertypes.PortID, "channel-0")
	require.ErrorIs(t, a.BankKeeper.SendCoins(ctx, wallet, escrow, luna(1)), recoverylock.ErrLocked)
	_, err = a.StakingKeeper.Delegate(ctx, wallet, sdkmath.NewInt(1), stakingtypes.Unbonded, lockValidator(t, a, ctx), true)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	require.Equal(t, start, a.BankKeeper.GetAllBalances(ctx, wallet))

	// unlisted accounts are unaffected
	fund(t, a, ctx, other, luna(10))
	require.NoError(t, a.BankKeeper.SendCoins(ctx, other, wallet, luna(5)))
	require.NoError(t, a.BankKeeper.SendCoins(ctx, wallet, recovery, luna(5)))
}

func TestRecoveryLockAppRevokesAuthzGrant(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockApp(t)
	walletKey := placeholderKey("recoverylock-test-listed-0")
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	wallet, payer := sdk.AccAddress(walletKey.PubKey().Address()), sdk.AccAddress(payerKey.PubKey().Address())
	grantee := placeholderAddress("recoverylock-unlisted")
	fund(t, app, ctx, wallet, luna(1_000))
	fund(t, app, ctx, payer, luna(1_000))

	url := sdk.MsgTypeURL(&banktypes.MsgSend{})
	expiry := ctx.BlockTime().Add(time.Hour)
	require.NoError(t, app.AuthzKeeper.SaveGrant(ctx, grantee, wallet, authz.NewGenericAuthorization(url), &expiry))
	revoke := &authz.MsgRevoke{Granter: wallet.String(), Grantee: grantee.String(), MsgTypeUrl: url}
	tx := signedTx(t, app, ctx, payer, []sdk.Msg{revoke}, luna(100), walletKey, payerKey)
	require.NoError(t, run(t, app, ctx, tx))
	grant, _ := app.AuthzKeeper.GetAuthorization(ctx, grantee, wallet, url)
	require.Nil(t, grant)
	require.Equal(t, luna(1_000), app.BankKeeper.GetAllBalances(ctx, wallet))
}

func TestRecoveryLockAppChecksContractExitAtExecution(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockApp(t)
	walletKey := placeholderKey("recoverylock-test-listed-0")
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	wallet, payer := sdk.AccAddress(walletKey.PubKey().Address()), sdk.AccAddress(payerKey.PubKey().Address())
	contract := placeholderAddress("recoverylock-unlisted")
	fund(t, app, ctx, wallet, luna(1_000))
	fund(t, app, ctx, payer, luna(1_000))

	exec := &wasmtypes.MsgExecuteContract{
		Sender:   wallet.String(),
		Contract: contract.String(),
		Msg:      []byte(`{"claim":{}}`),
	}
	tx := signedTx(t, app, ctx, payer, []sdk.Msg{exec}, luna(100), walletKey, payerKey)
	stakeCode := sha256.Sum256([]byte("cw20-stake"))
	app.RecoveryLock.SetContractCodes(fixtureContractCodes{checksum: stakeCode[:]})
	cache, _ := ctx.CacheContext()
	execCtx, err := app.AnteHandler()(cache, tx, false)
	require.NoError(t, err)

	blockedCode := sha256.Sum256([]byte("unlisted fixture code"))
	app.RecoveryLock.SetContractCodes(fixtureContractCodes{checksum: blockedCode[:]})
	msg := tx.GetMsgs()[0]
	handler := app.MsgServiceRouter().Handler(msg)
	require.NotNil(t, handler)
	_, err = handler(execCtx, msg)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	require.ErrorContains(t, err, "checksum")
}

type fixtureOwnerQuery struct {
	owner string
}

func (q fixtureOwnerQuery) QuerySmart(context.Context, sdk.AccAddress, []byte) ([]byte, error) {
	return json.Marshal(struct {
		Owner string `json:"owner"`
	}{Owner: q.owner})
}

func TestRecoveryLockAppChecksCurrentCW721Owner(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockApp(t)
	operatorKey := placeholderKey("recoverylock-unlisted")
	operator := sdk.AccAddress(operatorKey.PubKey().Address())
	listed := placeholderAddress("recoverylock-test-listed-0")
	fund(t, app, ctx, operator, luna(1_000))
	exec := &wasmtypes.MsgExecuteContract{
		Sender:   operator.String(),
		Contract: operator.String(),
		Msg:      []byte(fmt.Sprintf(`{"transfer_nft":{"recipient":%q,"token_id":"1"}}`, operator.String())),
	}
	tx := signedTx(t, app, ctx, nil, []sdk.Msg{exec}, luna(100), operatorKey)

	app.RecoveryLock.SetContractQuerier(fixtureOwnerQuery{owner: listed.String()})
	refusedCache, _ := ctx.CacheContext()
	_, err := app.AnteHandler()(refusedCache, tx, false)
	require.ErrorIs(t, err, recoverylock.ErrLocked)

	app.RecoveryLock.SetContractQuerier(fixtureOwnerQuery{owner: operator.String()})
	acceptedCache, _ := ctx.CacheContext()
	execCtx, err := app.AnteHandler()(acceptedCache, tx, false)
	require.NoError(t, err)

	app.RecoveryLock.SetContractQuerier(fixtureOwnerQuery{owner: listed.String()})
	msg := tx.GetMsgs()[0]
	handler := app.MsgServiceRouter().Handler(msg)
	require.NotNil(t, handler)
	_, err = handler(execCtx, msg)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	require.ErrorContains(t, err, "cw721")
}

func TestRecoveryLockAppRefusesCW20AllowanceDebitInAnte(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockApp(t)
	operatorKey := placeholderKey("recoverylock-unlisted")
	operator := sdk.AccAddress(operatorKey.PubKey().Address())
	listed := placeholderAddress("recoverylock-test-listed-0")
	fund(t, app, ctx, operator, luna(1_000))
	exec := &wasmtypes.MsgExecuteContract{
		Sender:   operator.String(),
		Contract: operator.String(),
		Msg:      []byte(fmt.Sprintf(`{"transfer_from":{"owner":%q,"recipient":%q,"amount":"1"}}`, listed.String(), operator.String())),
	}
	tx := signedTx(t, app, ctx, nil, []sdk.Msg{exec}, luna(100), operatorKey)
	_, err := app.AnteHandler()(ctx, tx, false)
	require.ErrorIs(t, err, recoverylock.ErrLocked)
	require.Equal(t, luna(1_000), app.BankKeeper.GetAllBalances(ctx, operator))
	require.Zero(t, app.AccountKeeper.GetAccount(ctx, operator).GetSequence())
}

// lockValidator stores a bonded validator and initialises its distribution
// records, so a delegation reaches the staking bank debit.
func lockValidator(t testing.TB, a *terraapp.TerraApp, ctx sdk.Context) stakingtypes.Validator {
	t.Helper()
	valAddr := sdk.ValAddress(placeholderAddress("recoverylock-test-validator"))
	val, err := stakingtypes.NewValidator(valAddr.String(), secp256k1.GenPrivKey().PubKey(), stakingtypes.Description{Moniker: "v"})
	require.NoError(t, err)
	val.Status = stakingtypes.Bonded
	require.NoError(t, a.StakingKeeper.SetValidator(ctx, val))
	require.NoError(t, a.DistrKeeper.Hooks().AfterValidatorCreated(ctx, valAddr))
	return val
}

func signedTx(t testing.TB, a *terraapp.TerraApp, ctx sdk.Context, payer sdk.AccAddress, msgs []sdk.Msg, fee sdk.Coins, keys ...*secp256k1.PrivKey) sdk.Tx {
	t.Helper()
	return signedLockTx(t, a, ctx, payer, msgs, fee, 400_000, "", keys...)
}

func signedLockTx(t testing.TB, a *terraapp.TerraApp, ctx sdk.Context, payer sdk.AccAddress, msgs []sdk.Msg, fee sdk.Coins, gas uint64, rawGranter string, keys ...*secp256k1.PrivKey) sdk.Tx {
	t.Helper()
	txConfig := a.GetTxConfig()
	acct := a.AccountKeeper
	b := txConfig.NewTxBuilder()
	require.NoError(t, b.SetMsgs(msgs...))
	if payer != nil {
		b.SetFeePayer(payer)
	}
	b.SetFeeAmount(fee)
	b.SetGasLimit(gas)
	if rawGranter != "" {
		b.(interface{ GetProtoTx() *txtypes.Tx }).GetProtoTx().AuthInfo.Fee.Granter = rawGranter
	}
	mode := signing.SignMode_SIGN_MODE_DIRECT
	sigs := make([]signing.SignatureV2, len(keys))
	for i, key := range keys {
		addr := sdk.AccAddress(key.PubKey().Address())
		require.NotNil(t, acct.GetAccount(ctx, addr), "account %s", addr)
		sigs[i] = signing.SignatureV2{PubKey: key.PubKey(), Data: &signing.SingleSignatureData{SignMode: mode}, Sequence: acct.GetAccount(ctx, addr).GetSequence()}
	}
	require.NoError(t, b.SetSignatures(sigs...))
	for i, key := range keys {
		addr := sdk.AccAddress(key.PubKey().Address())
		account := acct.GetAccount(ctx, addr)
		var err error
		sigs[i], err = clienttx.SignWithPrivKey(ctx, mode, authsigning.SignerData{
			Address: addr.String(), ChainID: ctx.ChainID(), AccountNumber: account.GetAccountNumber(),
			Sequence: account.GetSequence(), PubKey: key.PubKey(),
		}, b, key, txConfig, account.GetSequence())
		require.NoError(t, err)
	}
	require.NoError(t, b.SetSignatures(sigs...))
	encoded, err := txConfig.TxEncoder()(b.GetTx())
	require.NoError(t, err)
	decoded, err := txConfig.TxDecoder()(encoded)
	require.NoError(t, err)
	return decoded
}

// benchLockConfig returns a test configuration with n generated listed
// addresses, each with its own generated recovery address, and the eight fee
// payers in ../testdata.
func benchLockConfig(tb testing.TB, n int) (listed, params []byte) {
	tb.Helper()
	ac := address.NewBech32Codec(core.Bech32PrefixAccAddr)
	gen := func(prefix string, i int) string {
		digest := sha256.Sum256([]byte(fmt.Sprintf("%s-%d", prefix, i)))
		s, err := ac.BytesToString(digest[:20])
		require.NoError(tb, err)
		return s
	}
	var list strings.Builder
	recoveries := make(map[string]string, n)
	for i := 0; i < n; i++ {
		w := gen("recoverylock-bench-listed", i)
		list.WriteString(w + "\n")
		recoveries[w] = gen("recoverylock-bench-recovery", i)
	}
	base, err := os.ReadFile("../testdata/params.json")
	require.NoError(tb, err)
	var p map[string]any
	require.NoError(tb, json.Unmarshal(base, &p))
	listed = []byte(list.String())
	p["recovery_addresses"] = recoveries
	p["list_count"] = n
	p["list_sha256"] = fmt.Sprintf("%x", sha256.Sum256(listed))
	params, err = json.Marshal(p)
	require.NoError(tb, err)
	return listed, params
}

// BenchmarkRecoveryLockConfig10k measures the startup load and validation of
// a 10,000 address list.
func BenchmarkRecoveryLockConfig10k(b *testing.B) {
	ac := address.NewBech32Codec(core.Bech32PrefixAccAddr)
	b.Cleanup(recoverylock.UseTestConfig(benchLockConfig(b, 10_000)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if recoverylock.MustConfig("lockdev-1", ac, nil, nil) == nil {
			b.Fatal("config disabled")
		}
	}
}

// BenchmarkRecoveryLockDecorator10k measures the lock decorator for an
// ordinary bank send between unlisted accounts with an active 10,000 address
// list, and for an admitted recovery send of a listed wallet.
func BenchmarkRecoveryLockDecorator10k(b *testing.B) {
	setTerraPrefixes()
	enc := terraapp.MakeEncodingConfig()
	ac := address.NewBech32Codec(core.Bech32PrefixAccAddr)
	listed, params := benchLockConfig(b, 10_000)
	b.Cleanup(recoverylock.UseTestConfig(listed, params))
	cfg := recoverylock.MustConfig("lockdev-1", ac, nil, nil)
	lock := recoverylock.New(cfg, enc.Marshaler, ac, &withdrawStore{}, nil, func() int64 { return lockHeight })
	ctx := sdk.Context{}.WithContext(context.Background()).WithBlockHeight(lockHeight).WithBlockTime(time.Unix(1_750_000_000, 0))
	first := strings.SplitN(string(listed), "\n", 2)[0]
	var p map[string]any
	require.NoError(b, json.Unmarshal(params, &p))
	payer, err := ac.StringToBytes(p["fee_payers"].([]any)[0].(string))
	require.NoError(b, err)
	for _, bc := range []struct {
		name  string
		msg   sdk.Msg
		payer sdk.AccAddress
	}{
		{"unlisted-send", &banktypes.MsgSend{FromAddress: placeholderAddress("a").String(), ToAddress: placeholderAddress("b").String(), Amount: luna(1)}, nil},
		{"listed-recovery-send", &banktypes.MsgSend{FromAddress: first, ToAddress: p["recovery_addresses"].(map[string]any)[first].(string), Amount: luna(1)}, payer},
	} {
		b.Run(bc.name, func(b *testing.B) {
			tb := enc.TxConfig.NewTxBuilder()
			require.NoError(b, tb.SetMsgs(bc.msg))
			if bc.payer != nil {
				tb.SetFeePayer(bc.payer)
			}
			tb.SetFeeAmount(luna(1))
			tx := tb.GetTx()
			next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }
			d := recoverylock.Decorator{L: lock}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := d.AnteHandle(ctx, tx, false, next); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
