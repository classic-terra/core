//go:build recoverylock_test

package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	terraapp "github.com/classic-terra/core/v4/app"
	core "github.com/classic-terra/core/v4/types"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/gogoproto/proto"
	hookskeeper "github.com/cosmos/ibc-apps/modules/ibc-hooks/v10/keeper"
	icahost "github.com/cosmos/ibc-go/v10/modules/apps/27-interchain-accounts/host"
	icahosttypes "github.com/cosmos/ibc-go/v10/modules/apps/27-interchain-accounts/host/types"
	icatypes "github.com/cosmos/ibc-go/v10/modules/apps/27-interchain-accounts/types"
	transfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	connectiontypes "github.com/cosmos/ibc-go/v10/modules/core/03-connection/types"
	channeltypes "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	porttypes "github.com/cosmos/ibc-go/v10/modules/core/05-port/types"
	commitmenttypes "github.com/cosmos/ibc-go/v10/modules/core/23-commitment/types"
	host "github.com/cosmos/ibc-go/v10/modules/core/24-host"
	ibcexported "github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"github.com/stretchr/testify/require"
)

const lockConnection = "connection-0"

// lockPacketProofs commits the fixture packets on a source app and initializes
// the destination's Tendermint client with the corresponding commitment root.
func lockPacketProofs(t *testing.T, dest *terraapp.TerraApp, ctx sdk.Context, relayer sdk.AccAddress, packets ...channeltypes.Packet) []*channeltypes.MsgRecvPacket {
	t.Helper()
	const sourceChain = "lock-source-1"
	source, sourceCtx := lockBlockApp(t, sourceChain)
	sourceCtx = sourceCtx.WithBlockHeight(1).WithBlockTime(ctx.BlockTime().Add(-time.Minute))
	for _, packet := range packets {
		source.IBCKeeper.ChannelKeeper.SetPacketCommitment(sourceCtx, packet.SourcePort, packet.SourceChannel, packet.Sequence, channeltypes.CommitPacket(packet))
	}
	finalizeLockBlock(t, source, sourceCtx)
	finalizeLockBlock(t, source, sourceCtx)
	version := source.LastBlockHeight()
	appHash := source.CommitMultiStore().LastCommitID().Hash
	proofHeight := clienttypes.NewHeight(1, uint64(version)+1)
	state := ibctm.NewClientState(sourceChain, ibctm.DefaultTrustLevel, time.Hour, 24*time.Hour, time.Minute, proofHeight, commitmenttypes.GetSDKSpecs(), nil)
	validatorHash := sha256.Sum256([]byte("source validator fixture"))
	consensus := ibctm.NewConsensusState(sourceCtx.BlockTime(), commitmenttypes.NewMerkleRoot(appHash), validatorHash[:])
	clientID, err := dest.IBCKeeper.ClientKeeper.CreateClient(ctx, ibctm.ModuleName, dest.AppCodec().MustMarshal(state), dest.AppCodec().MustMarshal(consensus))
	require.NoError(t, err)
	counterparty := connectiontypes.NewCounterparty("07-tendermint-0", lockConnection, commitmenttypes.NewMerklePrefix([]byte(ibcexported.StoreKey)))
	dest.IBCKeeper.ConnectionKeeper.SetConnection(ctx, lockConnection, connectiontypes.NewConnectionEnd(
		connectiontypes.OPEN, clientID, counterparty, connectiontypes.GetCompatibleVersions(), 0,
	))

	messages := make([]*channeltypes.MsgRecvPacket, 0, len(packets))
	for _, packet := range packets {
		key := host.PacketCommitmentKey(packet.SourcePort, packet.SourceChannel, packet.Sequence)
		query, err := source.Query(ctx.Context(), &abci.RequestQuery{Path: "store/ibc/key", Data: key, Height: version, Prove: true})
		require.NoError(t, err)
		require.Zero(t, query.Code, query.Log)
		require.Equal(t, version, query.Height)
		proof, err := commitmenttypes.ConvertProofs(query.ProofOps)
		require.NoError(t, err)
		messages = append(messages, channeltypes.NewMsgRecvPacket(packet, source.AppCodec().MustMarshal(&proof), proofHeight, relayer.String()))
	}
	return messages
}

func deliverLockPacket(t *testing.T, app *terraapp.TerraApp, ctx sdk.Context, key *secp256k1.PrivKey, msg *channeltypes.MsgRecvPacket) (*abci.ExecTxResult, channeltypes.Acknowledgement) {
	t.Helper()
	tx := signedTx(t, app, ctx, nil, []sdk.Msg{msg}, luna(100), key)
	result := finalizeLockBlock(t, app, ctx, tx)[0]
	require.Zero(t, result.Code, result.Log)
	for _, event := range result.Events {
		if event.Type != channeltypes.EventTypeWriteAck {
			continue
		}
		for _, attribute := range event.Attributes {
			if attribute.Key != channeltypes.AttributeKeyAckHex {
				continue
			}
			raw, err := hex.DecodeString(attribute.Value)
			require.NoError(t, err)
			var ack channeltypes.Acknowledgement
			require.NoError(t, channeltypes.SubModuleCdc.UnmarshalJSON(raw, &ack))
			return result, ack
		}
	}
	t.Fatal("packet acknowledgement event missing")
	return nil, channeltypes.Acknowledgement{}
}

func TestRecoveryLockFinalizeBlockICS20WasmHook(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockBlockApp(t, lockChainID)
	relayerKey := secp256k1.GenPrivKey()
	relayer := sdk.AccAddress(relayerKey.PubKey().Address())
	wallet := placeholderAddress("recoverylock-test-listed-0")
	other := placeholderAddress("recoverylock-unlisted")
	fund(t, app, ctx, relayer, luna(10_000))

	const port, sourceChannel, destChannel = transfertypes.PortID, "channel-0", "channel-1"
	intermediate, err := hookskeeper.DeriveIntermediateSender(destChannel, other.String(), core.Bech32PrefixAccAddr)
	require.NoError(t, err)
	spender, err := sdk.AccAddressFromBech32(intermediate)
	require.NoError(t, err)
	before := ctx.WithBlockHeight(lockHeight - 1)
	initial := fmt.Sprintf(`[{"address":%q,"amount":"10"},{"address":%q,"amount":"10"}]`, wallet.String(), other.String())
	contract := lockCW20(t, app, before, relayer, initial)
	allowCW20(t, app, before, contract, spender, wallet, other)
	app.IBCKeeper.ChannelKeeper.SetChannel(ctx, port, destChannel, channeltypes.NewChannel(
		channeltypes.OPEN, channeltypes.UNORDERED, channeltypes.NewCounterparty(port, sourceChannel), []string{lockConnection}, transfertypes.V1,
	))

	packet := func(seq uint64, owner sdk.AccAddress) channeltypes.Packet {
		t.Helper()
		memo := fmt.Sprintf(`{"wasm":{"contract":%q,"msg":{"burn_from":{"owner":%q,"amount":"1"}}}}`, contract.String(), owner.String())
		data := transfertypes.NewFungibleTokenPacketData(core.MicroLunaDenom, "100", other.String(), contract.String(), memo)
		return channeltypes.NewPacket(data.GetBytes(), seq, port, sourceChannel, port, destChannel, clienttypes.NewHeight(1, 1000), 0)
	}
	msgs := lockPacketProofs(t, app, ctx, relayer, packet(1, wallet), packet(2, other))
	advanceToLock(t, app, ctx)
	result, refused := deliverLockPacket(t, app, ctx, relayerKey, msgs[0])
	require.False(t, refused.Success())
	require.Contains(t, fmt.Sprint(result.Events), "cw20 burn_from of a listed owner")
	_, accepted := deliverLockPacket(t, app, ctx, relayerKey, msgs[1])
	require.True(t, accepted.Success(), "%s", accepted.GetError())
	requireCW20Balance(t, app, ctx, contract, wallet, "10")
	requireCW20Balance(t, app, ctx, contract, other, "9")
}

func TestRecoveryLockFinalizeBlockICAHost(t *testing.T) {
	useLockTestConfig(t)
	app, ctx := lockBlockApp(t, lockChainID)
	// Provide channel version lookup for the fixture's ICA host route.
	// The keeper retains the app's recovery lock message router.
	hostKeeper := app.ICAHostKeeper
	hostKeeper.WithICS4Wrapper(app.IBCKeeper.ChannelKeeper)
	router := porttypes.NewRouter().AddRoute(icahosttypes.SubModuleName, icahost.NewIBCModule(hostKeeper))
	router.Seal()
	app.IBCKeeper.PortKeeper.Router = router
	relayerKey := secp256k1.GenPrivKey()
	relayer := sdk.AccAddress(relayerKey.PubKey().Address())
	wallet := placeholderAddress("recoverylock-test-listed-0")
	other := placeholderAddress("recoverylock-unlisted")
	recovery := placeholderAddress("recoverylock-test-recovery")
	fund(t, app, ctx, relayer, luna(10_000))
	fund(t, app, ctx, wallet, luna(1_000))
	fund(t, app, ctx, other, luna(1_000))
	const destPort = icatypes.HostPortID
	const sourceChannel, listedChannel, unlistedChannel = "channel-0", "channel-1", "channel-2"
	send := func(sender sdk.AccAddress, destChannel string) channeltypes.Packet {
		t.Helper()
		port, err := icatypes.NewControllerPortID(sender.String())
		require.NoError(t, err)
		metadata := icatypes.NewDefaultMetadata(lockConnection, lockConnection)
		metadata.Address = sender.String()
		version, err := json.Marshal(metadata)
		require.NoError(t, err)
		app.IBCKeeper.ChannelKeeper.SetChannel(ctx, destPort, destChannel, channeltypes.NewChannel(
			channeltypes.OPEN, channeltypes.ORDERED, channeltypes.NewCounterparty(port, sourceChannel), []string{lockConnection}, string(version),
		))
		app.IBCKeeper.ChannelKeeper.SetNextSequenceRecv(ctx, destPort, destChannel, 1)
		app.ICAHostKeeper.SetInterchainAccountAddress(ctx, lockConnection, port, sender.String())
		msg := &banktypes.MsgSend{FromAddress: sender.String(), ToAddress: recovery.String(), Amount: luna(1)}
		data, err := icatypes.SerializeCosmosTx(app.AppCodec(), []proto.Message{msg}, metadata.Encoding)
		require.NoError(t, err)
		payload := icatypes.InterchainAccountPacketData{Type: icatypes.EXECUTE_TX, Data: data}
		return channeltypes.NewPacket(payload.GetBytes(), 1, port, sourceChannel, destPort, destChannel, clienttypes.NewHeight(1, 1000), 0)
	}
	app.ICAHostKeeper.SetParams(ctx, icahosttypes.NewParams(true, []string{sdk.MsgTypeURL(&banktypes.MsgSend{})}))
	msgs := lockPacketProofs(t, app, ctx, relayer, send(wallet, listedChannel), send(other, unlistedChannel))
	advanceToLock(t, app, ctx)

	result, refused := deliverLockPacket(t, app, ctx, relayerKey, msgs[0])
	require.False(t, refused.Success())
	require.Contains(t, fmt.Sprint(result.Events), "listed accounts may act only in transactions paid by a fee payer")
	require.Equal(t, luna(1_000), app.BankKeeper.GetAllBalances(ctx, wallet))
	require.Empty(t, app.BankKeeper.GetAllBalances(ctx, recovery))

	_, accepted := deliverLockPacket(t, app, ctx, relayerKey, msgs[1])
	require.True(t, accepted.Success(), "%s", accepted.GetError())
	require.Equal(t, luna(999), app.BankKeeper.GetAllBalances(ctx, other))
	require.Equal(t, luna(1), app.BankKeeper.GetAllBalances(ctx, recovery))
}
