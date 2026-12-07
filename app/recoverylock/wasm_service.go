package recoverylock

import (
	"context"

	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"google.golang.org/grpc"
)

type dispatchCheckedKey struct{}

// wasmMsgService is the name of the wasm Msg service that MsgServices wraps.
const wasmMsgService = "cosmwasm.wasm.v1.Msg"

// MsgServices registers the Msg services of the modules on Inner, the
// BaseApp router, and wraps the wasm Msg service with WasmMsgServer.
type MsgServices struct {
	Inner gogogrpc.Server
	L     *Lock
}

// RegisterService registers ss on Inner, wrapped if it is the wasm Msg
// service.
func (r MsgServices) RegisterService(sd *grpc.ServiceDesc, ss any) {
	if s, ok := ss.(wasmtypes.MsgServer); ok && sd.ServiceName == wasmMsgService {
		ss = WasmMsgServer{MsgServer: s, L: r.L}
	}
	r.Inner.RegisterService(sd, ss)
}

// WasmMsgServer verifies the live checksum and token ownership immediately
// before execution. Router checks routed messages at dispatch.
type WasmMsgServer struct {
	wasmtypes.MsgServer
	L *Lock
}

// ExecuteContract checks msg and runs it.
func (s WasmMsgServer) ExecuteContract(goCtx context.Context, msg *wasmtypes.MsgExecuteContract) (*wasmtypes.MsgExecuteContractResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if s.L.active(ctx) {
		if checked, _ := ctx.Value(dispatchCheckedKey{}).(*wasmtypes.MsgExecuteContract); checked != msg {
			if sender, err := s.L.addr.StringToBytes(msg.Sender); err == nil && s.L.cfg.isListed(sender) {
				if err := s.L.checkRule(ctx, msg, sender); err != nil {
					return nil, err
				}
			}
			if err := s.L.checkContractSpend(ctx, msg); err != nil {
				return nil, err
			}
		}
	}
	return s.MsgServer.ExecuteContract(goCtx, msg)
}

func (l *Lock) checkContractSpend(ctx sdk.Context, msg sdk.Msg) error {
	if err := l.checkWasmSpends(msg); err != nil {
		return err
	}
	return l.checkCW721Approval(ctx, msg)
}
