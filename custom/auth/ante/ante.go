package ante

import (
	corestoretypes "cosmossdk.io/core/store"
	errorsmod "cosmossdk.io/errors"
	txsigning "cosmossdk.io/x/tx/signing"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	"github.com/classic-terra/core/v4/app/recoverylock"
	dyncommante "github.com/classic-terra/core/v4/x/dyncomm/ante"
	dyncommkeeper "github.com/classic-terra/core/v4/x/dyncomm/keeper"
	taxkeeper "github.com/classic-terra/core/v4/x/tax/keeper"
	taxexemptionkeeper "github.com/classic-terra/core/v4/x/taxexemption/keeper"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	distributionkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	ibcante "github.com/cosmos/ibc-go/v10/modules/core/ante"
	ibckeeper "github.com/cosmos/ibc-go/v10/modules/core/keeper"
)

// HandlerOptions are the options required for constructing a default SDK AnteHandler.
type HandlerOptions struct {
	AccountKeeper          ante.AccountKeeper
	BankKeeper             BankKeeper
	ExtensionOptionChecker ante.ExtensionOptionChecker
	FeegrantKeeper         ante.FeegrantKeeper
	OracleKeeper           OracleKeeper
	TreasuryKeeper         TreasuryKeeper
	TaxExemptionKeeper     taxexemptionkeeper.Keeper
	SignModeHandler        *txsigning.HandlerMap
	SigGasConsumer         ante.SignatureVerificationGasConsumer
	TxFeeChecker           ante.TxFeeChecker
	IBCKeeper              ibckeeper.Keeper
	WasmKeeper             *wasmkeeper.Keeper
	DistributionKeeper     distributionkeeper.Keeper
	GovKeeper              govkeeper.Keeper
	WasmConfig             *wasmtypes.NodeConfig
	TXCounterStore         corestoretypes.KVStoreService
	DyncommKeeper          dyncommkeeper.Keeper
	StakingKeeper          *stakingkeeper.Keeper
	TaxKeeper              *taxkeeper.Keeper
	Cdc                    codec.BinaryCodec
	// RecoveryLock is nil unless the embedded recovery lock configuration is
	// enabled; a nil lock adds no decorator.
	RecoveryLock *recoverylock.Lock
}

// NewAnteHandler returns an AnteHandler that checks and increments sequence
// numbers, checks signatures & account numbers, and deducts fees from the first
// signer.
func NewAnteHandler(options HandlerOptions) (sdk.AnteHandler, error) {
	if options.AccountKeeper == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "account keeper is required for ante builder")
	}

	if options.BankKeeper == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "bank keeper is required for ante builder")
	}

	if options.OracleKeeper == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "oracle keeper is required for ante builder")
	}

	if options.TreasuryKeeper == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "treasury keeper is required for ante builder")
	}

	if options.SignModeHandler == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "sign mode handler is required for ante builder")
	}

	if options.WasmConfig == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "wasm config is required for ante builder")
	}

	if options.TXCounterStore == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "tx counter store service is required for ante builder")
	}

	if options.TaxKeeper == nil {
		return nil, errorsmod.Wrap(sdkerrors.ErrLogic, "tax handler is required for ante builder")
	}

	anteDecorators := []sdk.AnteDecorator{
		ante.NewSetUpContextDecorator(), // outermost AnteDecorator. SetUpContext must be called first
		wasmkeeper.NewLimitSimulationGasDecorator(options.WasmConfig.SimulationGasLimit),
		wasmkeeper.NewCountTXDecorator(options.TXCounterStore),
		wasmkeeper.NewGasRegisterDecorator(options.WasmKeeper.GetGasRegister()),
		ante.NewExtensionOptionsDecorator(options.ExtensionOptionChecker),
		ante.NewValidateBasicDecorator(),
		ante.NewTxTimeoutHeightDecorator(),
		ante.NewValidateMemoDecorator(options.AccountKeeper),
		// SpammingPreventionDecorator prevents spamming oracle vote tx attempts at same height
		NewSpammingPreventionDecorator(options.OracleKeeper),
		NewIBCTransferSpamPreventionDecorator(), // prevents spamming IBC transfer tx with long memo and receiver
		// MinInitialDepositDecorator prevents submitting governance proposal low initial deposit
		NewMinInitialDepositDecorator(options.GovKeeper, options.TreasuryKeeper),
	}
	if options.RecoveryLock != nil {
		// before fee and tax deduction and signature checks; nil when the lock is disabled
		anteDecorators = append(anteDecorators, recoverylock.Decorator{L: options.RecoveryLock})
	}
	anteDecorators = append(anteDecorators,
		ante.NewConsumeGasForTxSizeDecorator(options.AccountKeeper),
		NewFeeDecorator(options.AccountKeeper, options.BankKeeper, options.FeegrantKeeper, options.TaxExemptionKeeper, options.TreasuryKeeper, options.DistributionKeeper, *options.TaxKeeper),
		dyncommante.NewDyncommDecorator(options.Cdc, options.DyncommKeeper, options.StakingKeeper),

		// Do not add any other decorators below this point unless explicitly explain.
		ante.NewSetPubKeyDecorator(options.AccountKeeper), // SetPubKeyDecorator must be called before all signature verification decorators
		ante.NewValidateSigCountDecorator(options.AccountKeeper),
		ante.NewSigGasConsumeDecorator(options.AccountKeeper, options.SigGasConsumer),
		ante.NewSigVerificationDecorator(options.AccountKeeper, options.SignModeHandler),
		ante.NewIncrementSequenceDecorator(options.AccountKeeper),
		ibcante.NewRedundantRelayDecorator(&options.IBCKeeper),
	)

	if options.RecoveryLock != nil {
		anteDecorators = append(anteDecorators, recoverylock.ContractDecorator{L: options.RecoveryLock})
	}

	return sdk.ChainAnteDecorators(anteDecorators...), nil
}
