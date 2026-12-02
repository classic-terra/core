package types

const (
	ModuleName = "tax"
	StoreKey   = ModuleName

	RouterKey = ModuleName

	ContextKeyTaxReverseCharge = "tax.reverse_charge"
	ContextKeyTaxDue           = "tax.due"
	ContextKeyTaxPayer         = "tax.payer"
	ContextKeyTaxRate          = "tax.rate"

	EventTypeTax                  = "tax_payment"
	EventTypeTaxRefund            = "tax_refund"
	AttributeKeyReverseCharge     = "reverse_charge"
	AttributeValueReverseCharge   = "true"
	AttributeValueNoReverseCharge = "false"
	AttributeKeyTaxAmount         = "tax_amount"

	EventTypeDynamicBurnTax = "dynamic_burn_tax"
	AttributeKeyBurnTaxRate = "burn_tax_rate"
	AttributeKeyBlockVolume = "block_volume"
	AttributeKeyVolumeEMA   = "volume_ema"
)

// Key defines the store key for tax.
var (
	ParamsKey = []byte{0x1}

	// DynamicBurnTaxStateKey stores the dynamic burn tax state.
	DynamicBurnTaxStateKey = []byte{0x2}
	// BlockVolumeKey stores the taxable volume (in uluna) of the current
	// block. It is reset in every EndBlock.
	BlockVolumeKey = []byte{0x3}
)
