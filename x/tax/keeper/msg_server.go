package keeper

import (
	"context"

	errorsmod "cosmossdk.io/errors"
	"github.com/classic-terra/core/v4/x/tax/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
)

type msgServer struct {
	Keeper
}

var _ types.MsgServer = msgServer{}

// NewMsgServerImpl returns an implementation of the tax MsgServer interface
// for the provided Keeper.
func NewMsgServerImpl(keeper Keeper) types.MsgServer {
	return &msgServer{Keeper: keeper}
}

func (k msgServer) UpdateParams(goCtx context.Context, req *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if k.GetAuthority() != req.Authority {
		return nil, errorsmod.Wrapf(govtypes.ErrInvalidSigner, "invalid authority; expected %s, got %s", k.GetAuthority(), req.Authority)
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	oldParams := k.GetParams(ctx)
	if err := k.SetParams(ctx, req.Params); err != nil {
		return nil, err
	}

	switch {
	case req.Params.DynamicBurnTaxEnabled && !oldParams.DynamicBurnTaxEnabled:
		// enabling: start from the static burn tax rate
		k.InitDynamicBurnTaxState(ctx, req.Params)
	case !req.Params.DynamicBurnTaxEnabled && oldParams.DynamicBurnTaxEnabled:
		// disabling: fall back to the static burn tax rate
		k.DeleteDynamicBurnTaxState(ctx)
	}

	return &types.MsgUpdateParamsResponse{}, nil
}
