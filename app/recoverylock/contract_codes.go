package recoverylock

import (
	"context"
	"encoding/hex"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ContractCodes reads the checksum of the code a contract currently runs.
type ContractCodes interface {
	GetContractInfo(context.Context, sdk.AccAddress) *wasmtypes.ContractInfo
	GetCodeInfo(context.Context, uint64) *wasmtypes.CodeInfo
}

// SetContractCodes attaches the code reader during app construction.
func (l *Lock) SetContractCodes(reader ContractCodes) {
	l.contractCodes = reader
}

func (l *Lock) contractKind(ctx sdk.Context, contract string) (string, error) {
	if l.contractCodes == nil {
		return "", lockedf("contract code reader is unavailable")
	}
	addr, err := l.addr.StringToBytes(contract)
	if err != nil {
		return "", err
	}
	info := l.contractCodes.GetContractInfo(ctx, addr)
	if info == nil {
		return "", lockedf("contract information is unavailable")
	}
	code := l.contractCodes.GetCodeInfo(ctx, info.CodeID)
	if code == nil {
		return "", lockedf("contract code information is unavailable")
	}
	kind, ok := l.cfg.contractChecksums[hex.EncodeToString(code.CodeHash)]
	if !ok {
		return "", lockedf("contract checksum is outside the recovery allowlist")
	}
	return kind, nil
}
