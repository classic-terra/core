//go:build recoverylock_test

package integration_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	terraapp "github.com/classic-terra/core/v4/app"
	"github.com/classic-terra/core/v4/app/recoverylock"
	apptesting "github.com/classic-terra/core/v4/app/testing"
	core "github.com/classic-terra/core/v4/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
)

// lockBlockApp initializes genesis through BaseApp and commits the first
// finalized block before returning the app for fixture setup.
func lockBlockApp(t *testing.T, chainID string) (*terraapp.TerraApp, sdk.Context) {
	t.Helper()
	setTerraPrefixes()
	app := terraapp.NewTerraApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, nil,
		t.TempDir(), terraapp.MakeEncodingConfig(), simtestutil.EmptyAppOptions{}, nil, baseapp.SetChainID(chainID))
	if chainID == lockChainID {
		require.NotNil(t, app.RecoveryLock)
	}
	pub, err := apptesting.NewPV().GetPubKey()
	require.NoError(t, err)
	vals := cmttypes.NewValidatorSet([]*cmttypes.Validator{cmttypes.NewValidator(pub, 1)})
	key := secp256k1.GenPrivKey()
	account := authtypes.NewBaseAccount(key.PubKey().Address().Bytes(), key.PubKey(), 0, 0)
	cdc := app.AppCodec()
	genesis, err := simtestutil.GenesisStateWithValSet(cdc, app.DefaultGenesis(), vals, []authtypes.GenesisAccount{account})
	require.NoError(t, err)

	staking := stakingtypes.GetGenesisStateFromAppState(cdc, genesis)
	staking.Params.BondDenom = core.MicroLunaDenom
	genesis[stakingtypes.ModuleName] = cdc.MustMarshalJSON(staking)

	bank := banktypes.GetGenesisStateFromAppState(cdc, genesis)
	require.Len(t, bank.Balances, 1)
	bonded := luna(sdk.DefaultPowerReduction.Int64())
	bank.Balances[0].Coins = bonded
	bank.Supply = bonded
	genesis[banktypes.ModuleName] = cdc.MustMarshalJSON(bank)

	mint := minttypes.DefaultGenesisState()
	mint.Params.MintDenom = core.MicroLunaDenom
	genesis[minttypes.ModuleName] = cdc.MustMarshalJSON(mint)

	state, err := json.Marshal(genesis)
	require.NoError(t, err)
	at := time.Unix(1_750_000_000, 0)
	res, err := app.InitChain(&abci.RequestInitChain{
		ChainId: chainID, InitialHeight: 1, Time: at.Add(-time.Hour),
		ConsensusParams: apptesting.DefaultConsensusParams, AppStateBytes: state,
	})
	require.NoError(t, err)
	require.Len(t, res.Validators, 1)
	ctx := app.NewUncachedContext(false, cmtproto.Header{Height: lockHeight, ChainID: chainID, Time: at})
	finalizeLockBlock(t, app, ctx.WithBlockTime(at.Add(-time.Minute)))
	tax := app.TaxKeeper.GetParams(ctx)
	tax.GasPrices = sdk.NewDecCoins()
	tax.BurnTaxRate = sdkmath.LegacyNewDecWithPrec(15, 3)
	require.NoError(t, app.TaxKeeper.SetParams(ctx, tax))
	return app, ctx
}

func finalizeLockBlock(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context, txs ...sdk.Tx) []*abci.ExecTxResult {
	t.Helper()
	payloads := make([][]byte, len(txs))
	for i, tx := range txs {
		var err error
		payloads[i], err = app.GetTxConfig().TxEncoder()(tx)
		require.NoError(t, err)
	}
	res, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{
		Height: app.LastBlockHeight() + 1, Time: ctx.BlockTime(), Txs: payloads,
	})
	require.NoError(t, err)
	_, err = app.Commit()
	require.NoError(t, err)
	require.Len(t, res.TxResults, len(txs))
	return res.TxResults
}

func advanceToLock(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context) {
	t.Helper()
	for app.LastBlockHeight() < lockHeight-1 {
		finalizeLockBlock(t, app, ctx.WithBlockTime(ctx.BlockTime().Add(time.Duration(app.LastBlockHeight()-lockHeight)*time.Second)))
	}
}

func TestRecoveryLockFinalizeBlockFeesAndWithdrawals(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockBlockApp(t, lockChainID)
	taxParams := app.TaxKeeper.GetParams(ctx)
	gasPrice := sdkmath.LegacyNewDecWithPrec(1, 4)
	taxParams.GasPrices = sdk.NewDecCoins(
		sdk.NewDecCoinFromDec(core.MicroLunaDenom, gasPrice),
		sdk.NewDecCoinFromDec(core.MicroUSDDenom, gasPrice),
	)
	require.NoError(t, app.TaxKeeper.SetParams(ctx, taxParams))
	walletKey := placeholderKey("recoverylock-test-listed-0")
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	wallet, payer := sdk.AccAddress(walletKey.PubKey().Address()), sdk.AccAddress(payerKey.PubKey().Address())
	recovery := placeholderAddress("recoverylock-test-recovery")
	other := placeholderAddress("recoverylock-unlisted")
	ustc := func(n int64) sdk.Coin { return sdk.NewInt64Coin(core.MicroUSDDenom, n) }
	fund(t, app, ctx, wallet, luna(1_000_000).Add(ustc(1_000_000)))
	fund(t, app, ctx, payer, luna(1_000_000).Add(ustc(1_000_000)))
	before := ctx.WithBlockHeight(lockHeight - 1)
	validators, err := app.StakingKeeper.GetBondedValidatorsByPower(before)
	require.NoError(t, err)
	require.NotEmpty(t, validators)
	validator := validators[0]
	_, err = app.StakingKeeper.Delegate(before, wallet, sdkmath.NewInt(20_000), stakingtypes.Unbonded, validator, true)
	require.NoError(t, err)
	rewards := luna(20_000)
	require.NoError(t, app.BankKeeper.MintCoins(before, minttypes.ModuleName, rewards))
	require.NoError(t, app.BankKeeper.SendCoinsFromModuleToModule(before, minttypes.ModuleName, distrtypes.ModuleName, rewards))
	require.NoError(t, app.DistrKeeper.AllocateTokensToValidator(before, validator, sdk.NewDecCoinsFromCoins(rewards...)))

	advanceToLock(t, app, ctx)
	deliver := func(fee sdk.Coins, messages ...sdk.Msg) *abci.ExecTxResult {
		t.Helper()
		tx := signedTx(t, app, ctx, payer, messages, fee, walletKey, payerKey)
		return finalizeLockBlock(t, app, ctx, tx)[0]
	}
	send := func(destination sdk.AccAddress, amount sdk.Coins) *banktypes.MsgSend {
		return &banktypes.MsgSend{FromAddress: wallet.String(), ToAddress: destination.String(), Amount: amount}
	}
	bank := app.BankKeeper
	sequence := func(addr sdk.AccAddress) uint64 { return app.AccountKeeper.GetAccount(ctx, addr).GetSequence() }
	walletBefore, payerBefore := bank.GetAllBalances(ctx, wallet), bank.GetAllBalances(ctx, payer)
	walletSequence, payerSequence := sequence(wallet), sequence(payer)
	assertRefused := func(result *abci.ExecTxResult) {
		t.Helper()
		require.Equal(t, recoverylock.ErrLocked.ABCICode(), result.Code, result.Log)
		require.Equal(t, walletBefore, bank.GetAllBalances(ctx, wallet))
		require.Equal(t, payerBefore, bank.GetAllBalances(ctx, payer))
		require.Equal(t, walletSequence, sequence(wallet))
		require.Equal(t, payerSequence, sequence(payer))
	}
	assertRefused(deliver(luna(100), send(other, luna(1_000))))
	setWithdraw := &distrtypes.MsgSetWithdrawAddress{DelegatorAddress: wallet.String(), WithdrawAddress: recovery.String()}
	withdraw := &distrtypes.MsgWithdrawDelegatorReward{DelegatorAddress: wallet.String(), ValidatorAddress: validator.OperatorAddress}
	assertRefused(deliver(luna(100), setWithdraw, withdraw))

	fee := sdk.NewCoins(ustc(100))
	result := deliver(fee, setWithdraw)
	require.Zero(t, result.Code, result.Log)
	require.Equal(t, payerBefore.Sub(fee...), bank.GetAllBalances(ctx, payer))
	withdrawalAddr, err := app.DistrKeeper.GetDelegatorWithdrawAddr(ctx, wallet)
	require.NoError(t, err)
	require.Equal(t, recovery, withdrawalAddr)

	result = deliver(luna(100), withdraw)
	require.Zero(t, result.Code, result.Log)
	require.True(t, bank.GetBalance(ctx, recovery, core.MicroLunaDenom).IsPositive())

	undelegate := &stakingtypes.MsgUndelegate{DelegatorAddress: wallet.String(), ValidatorAddress: validator.OperatorAddress, Amount: sdk.NewInt64Coin(core.MicroLunaDenom, 10_000)}
	result = deliver(luna(100), undelegate)
	require.Zero(t, result.Code, result.Log)
	valAddr, err := sdk.ValAddressFromBech32(validator.OperatorAddress)
	require.NoError(t, err)
	unbonding, err := app.StakingKeeper.GetUnbondingDelegation(ctx, wallet, valAddr)
	require.NoError(t, err)
	require.Len(t, unbonding.Entries, 1)
	require.Equal(t, undelegate.Amount.Amount, unbonding.Entries[0].Balance)

	principal := luna(100_000).Add(ustc(100_000))
	credited := luna(98_500).Add(ustc(98_500))
	recoveryBefore := bank.GetAllBalances(ctx, recovery)
	walletBefore = bank.GetAllBalances(ctx, wallet)
	payerBefore = bank.GetAllBalances(ctx, payer)
	result = deliver(luna(100), send(recovery, principal))
	require.Zero(t, result.Code, result.Log)
	require.Equal(t, walletBefore.Sub(principal...), bank.GetAllBalances(ctx, wallet))
	require.Equal(t, recoveryBefore.Add(credited...), bank.GetAllBalances(ctx, recovery))
	require.Equal(t, payerBefore.Sub(luna(100)...), bank.GetAllBalances(ctx, payer))
	require.Equal(t, walletSequence+4, sequence(wallet))
	require.Equal(t, payerSequence+4, sequence(payer))
}

func lockCW20(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context, owner sdk.AccAddress, initial string) sdk.AccAddress {
	t.Helper()
	wasm, err := os.ReadFile("../testdata/cw20_base_v1.1.2.wasm")
	require.NoError(t, err)
	store := &wasmtypes.MsgStoreCode{Sender: owner.String(), WASMByteCode: wasm}
	res, err := app.MsgServiceRouter().Handler(store)(ctx, store)
	require.NoError(t, err)
	var code wasmtypes.MsgStoreCodeResponse
	require.NoError(t, app.AppCodec().Unmarshal(res.MsgResponses[0].Value, &code))
	init := &wasmtypes.MsgInstantiateContract{
		Sender: owner.String(), CodeID: code.CodeID, Label: "lock fixture",
		Msg: []byte(fmt.Sprintf(`{"name":"Fixture","symbol":"LOCK","decimals":6,"initial_balances":%s}`, initial)),
	}
	res, err = app.MsgServiceRouter().Handler(init)(ctx, init)
	require.NoError(t, err)
	var contract wasmtypes.MsgInstantiateContractResponse
	require.NoError(t, app.AppCodec().Unmarshal(res.MsgResponses[0].Value, &contract))
	addr, err := sdk.AccAddressFromBech32(contract.Address)
	require.NoError(t, err)
	return addr
}

func cw20Execute(sender, contract sdk.AccAddress, body string) *wasmtypes.MsgExecuteContract {
	return &wasmtypes.MsgExecuteContract{Sender: sender.String(), Contract: contract.String(), Msg: []byte(body)}
}

func allowCW20(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context, contract, spender sdk.AccAddress, owners ...sdk.AccAddress) {
	t.Helper()
	for _, owner := range owners {
		msg := cw20Execute(owner, contract, fmt.Sprintf(`{"increase_allowance":{"spender":%q,"amount":"10"}}`, spender.String()))
		_, err := app.MsgServiceRouter().Handler(msg)(ctx, msg)
		require.NoError(t, err)
	}
}

func requireCW20Balance(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context, contract, owner sdk.AccAddress, amount string) {
	t.Helper()
	query := fmt.Appendf(nil, `{"balance":{"address":%q}}`, owner.String())
	res, err := app.WasmKeeper.QuerySmart(ctx, contract, query)
	require.NoError(t, err)
	require.JSONEq(t, fmt.Sprintf(`{"balance":%q}`, amount), string(res))
}

func TestRecoveryLockFinalizeBlockCW20Owner(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockBlockApp(t, lockChainID)
	wallet := placeholderAddress("recoverylock-test-listed-0")
	other := placeholderAddress("recoverylock-unlisted")
	operatorKey := secp256k1.GenPrivKey()
	operator := sdk.AccAddress(operatorKey.PubKey().Address())
	fund(t, app, ctx, operator, luna(10_000))
	before := ctx.WithBlockHeight(lockHeight - 1)
	initial := fmt.Sprintf(`[{"address":%q,"amount":"10"},{"address":%q,"amount":"10"}]`, wallet.String(), other.String())
	contract := lockCW20(t, app, before, operator, initial)
	allowCW20(t, app, before, contract, operator, wallet, other)
	advanceToLock(t, app, ctx)
	for _, action := range []struct{ name, fields string }{
		{"send_from", fmt.Sprintf(`,"contract":%q,"msg":"e30="`, operator.String())},
		{"burn_from", ""},
	} {
		body := fmt.Sprintf(`{%q:{"owner":%q,"amount":"1"%s}}`, action.name, wallet.String(), action.fields)
		tx := signedTx(t, app, ctx, nil, []sdk.Msg{cw20Execute(operator, contract, body)}, luna(100), operatorKey)
		result := finalizeLockBlock(t, app, ctx, tx)[0]
		require.Equal(t, recoverylock.ErrLocked.ABCICode(), result.Code, result.Log)
		require.Contains(t, result.Log, action.name)
		require.Equal(t, luna(10_000), app.BankKeeper.GetAllBalances(ctx, operator))
		require.Zero(t, app.AccountKeeper.GetAccount(ctx, operator).GetSequence())
	}
	body := fmt.Sprintf(`{"burn_from":{"owner":%q,"amount":"1"}}`, other.String())
	tx := signedTx(t, app, ctx, nil, []sdk.Msg{cw20Execute(operator, contract, body)}, luna(100), operatorKey)
	result := finalizeLockBlock(t, app, ctx, tx)[0]
	require.Zero(t, result.Code, result.Log)
	requireCW20Balance(t, app, ctx, contract, other, "9")
	requireCW20Balance(t, app, ctx, contract, wallet, "10")
}

func TestRecoveryLockFinalizeBlockMigratedExit(t *testing.T) {
	// Use the Wasm fixtures from the signed migration test in CosmosContracts/juno at
	// f3ed8a3f947bce5010ce2d9d411095ebe4d62120 (interchaintest/contracts).
	stakeCode, err := os.ReadFile("../testdata/cw20_stake.wasm")
	require.NoError(t, err)
	migrationCode, err := os.ReadFile("../testdata/clock_example_migrate.wasm")
	require.NoError(t, err)
	listed, err := os.ReadFile("../testdata/listed.txt")
	require.NoError(t, err)
	params, err := os.ReadFile("../testdata/params.json")
	require.NoError(t, err)
	var manifest map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(params, &manifest))
	stakeHash := sha256.Sum256(stakeCode)
	manifest["contract_checksums"] = json.RawMessage(fmt.Sprintf(`{"%x":"cw20-stake"}`, stakeHash))
	params, err = json.Marshal(manifest)
	require.NoError(t, err)
	t.Cleanup(recoverylock.UseTestConfig(listed, params))

	app, ctx := lockBlockApp(t, lockChainID)
	before := ctx.WithBlockHeight(lockHeight - 3)
	walletKey := placeholderKey("recoverylock-test-listed-0")
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	adminKey := secp256k1.GenPrivKey()
	wallet := sdk.AccAddress(walletKey.PubKey().Address())
	payer := sdk.AccAddress(payerKey.PubKey().Address())
	admin := sdk.AccAddress(adminKey.PubKey().Address())
	for _, address := range []sdk.AccAddress{wallet, payer, admin} {
		fund(t, app, ctx, address, luna(1_000_000))
	}

	token := lockCW20(t, app, before, admin, fmt.Sprintf(`[{"address":%q,"amount":"100"}]`, wallet.String()))
	keeper := wasmkeeper.NewGovPermissionKeeper(&app.WasmKeeper)
	access := &wasmtypes.AccessConfig{Permission: wasmtypes.AccessTypeEverybody}
	stakeID, checksum, err := keeper.Create(before, admin, stakeCode, access)
	require.NoError(t, err)
	require.Equal(t, stakeHash[:], checksum)
	migrationID, _, err := keeper.Create(before, admin, migrationCode, access)
	require.NoError(t, err)
	stake, _, err := keeper.Instantiate(before, stakeID, admin, admin,
		fmt.Appendf(nil, `{"token_address":%q,"unstaking_duration":{"height":1}}`, token.String()), "stake", nil)
	require.NoError(t, err)
	_, err = keeper.Execute(before, token, wallet, fmt.Appendf(nil,
		`{"send":{"contract":%q,"amount":"100","msg":"eyJzdGFrZSI6e319"}}`, stake.String()), nil)
	require.NoError(t, err)
	_, err = keeper.Execute(before, stake, wallet, []byte(`{"unstake":{"amount":"100"}}`), nil)
	require.NoError(t, err)
	advanceToLock(t, app, ctx)

	migrate := &wasmtypes.MsgMigrateContract{Sender: admin.String(), Contract: stake.String(), CodeID: migrationID, Msg: []byte(`{}`)}
	claim := cw20Execute(wallet, stake, `{"claim":{}}`)
	tx := signedLockTx(t, app, ctx, payer, []sdk.Msg{migrate, claim}, luna(100), 2_000_000, "", adminKey, walletKey, payerKey)
	result := finalizeLockBlock(t, app, ctx, tx)[0]
	require.Equal(t, recoverylock.ErrLocked.ABCICode(), result.Code, result.Log)
	require.Contains(t, result.Log, "message index: 1")
	require.Contains(t, result.Log, "contract checksum")
	require.Equal(t, stakeID, app.WasmKeeper.GetContractInfo(ctx, stake).CodeID)
	requireCW20Balance(t, app, ctx, token, wallet, "0")

	control := signedLockTx(t, app, ctx, payer, []sdk.Msg{claim}, luna(100), 2_000_000, "", walletKey, payerKey)
	result = finalizeLockBlock(t, app, ctx, control)[0]
	require.Zero(t, result.Code, result.Log)
	requireCW20Balance(t, app, ctx, token, wallet, "100")
}

func TestRecoveryLockMalformedFeeGranterModes(t *testing.T) {
	baseline, baselineCtx := lockBlockApp(t, "fee-granter-control")
	require.Nil(t, baseline.RecoveryLock)
	useLockTestConfig(t)
	app, ctx := lockBlockApp(t, lockChainID)
	listedKey := placeholderKey("recoverylock-test-listed-0")
	unlistedKey := secp256k1.GenPrivKey()
	payerKey := placeholderKey("recoverylock-test-fee-payer-0")
	listed := sdk.AccAddress(listedKey.PubKey().Address())
	unlisted := sdk.AccAddress(unlistedKey.PubKey().Address())
	payer := sdk.AccAddress(payerKey.PubKey().Address())
	recovery := placeholderAddress("recoverylock-test-recovery")
	for _, addr := range []sdk.AccAddress{listed, unlisted, payer} {
		fund(t, app, ctx, addr, luna(1_000))
	}
	fund(t, baseline, baselineCtx, unlisted, luna(1_000))
	advanceToLock(t, app, ctx)
	advanceToLock(t, baseline, baselineCtx)

	send := func(from sdk.AccAddress) []sdk.Msg {
		return []sdk.Msg{banktypes.NewMsgSend(from, recovery, luna(1))}
	}
	const malformed = "not-an-address"
	listedTx := signedLockTx(t, app, ctx, payer, send(listed), luna(100), 400_000, malformed, listedKey, payerKey)
	unlistedTx := signedLockTx(t, app, ctx, nil, send(unlisted), luna(100), 400_000, malformed, unlistedKey)
	baselineTx := signedLockTx(t, baseline, baselineCtx, nil, send(unlisted), luna(100), 400_000, malformed, unlistedKey)
	require.NotPanics(t, func() {
		_, err := (recoverylock.Decorator{L: app.RecoveryLock}).AnteHandle(ctx, unlistedTx, false,
			func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil })
		require.NoError(t, err)
	})

	for _, mode := range []abci.CheckTxType{abci.CheckTxType_New, abci.CheckTxType_Recheck} {
		check := func(app *terraapp.TerraApp, tx sdk.Tx) *abci.ResponseCheckTx {
			raw, err := app.GetTxConfig().TxEncoder()(tx)
			require.NoError(t, err)
			if mode == abci.CheckTxType_Recheck {
				// Seed the entry so Terra's parity handler reaches the ReCheckTx ante path.
				decoded, err := app.GetTxConfig().TxDecoder()(raw)
				require.NoError(t, err)
				require.NoError(t, app.Mempool().Insert(ctx, decoded))
			}
			res, err := app.CheckTx(&abci.RequestCheckTx{Tx: raw, Type: mode})
			require.NoError(t, err)
			return res
		}
		listedResult := check(app, listedTx)
		require.Equal(t, recoverylock.ErrLocked.ABCICode(), listedResult.Code, listedResult.Log)
		require.Contains(t, listedResult.Log, "fee grants are not allowed")
		unlistedResult, control := check(app, unlistedTx), check(baseline, baselineTx)
		require.NotZero(t, control.Code)
		require.Equal(t, control.Code, unlistedResult.Code, unlistedResult.Log)
		require.Equal(t, control.Codespace, unlistedResult.Codespace)
	}
	results := finalizeLockBlock(t, app, ctx, listedTx, unlistedTx)
	control := finalizeLockBlock(t, baseline, baselineCtx, baselineTx)[0]
	require.Equal(t, recoverylock.ErrLocked.ABCICode(), results[0].Code, results[0].Log)
	require.Contains(t, results[0].Log, "fee grants are not allowed")
	require.NotZero(t, control.Code)
	require.Equal(t, control.Code, results[1].Code, results[1].Log)
	require.Equal(t, control.Codespace, results[1].Codespace)
	for _, addr := range []sdk.AccAddress{listed, unlisted, payer} {
		require.Equal(t, luna(1_000), app.BankKeeper.GetAllBalances(ctx, addr))
		require.Zero(t, app.AccountKeeper.GetAccount(ctx, addr).GetSequence())
	}
}
