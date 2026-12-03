package lnd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"unicode"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	peersrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/peersrpc"
	routerrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/routerrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// Gateway is the outbound adapter talking to LND nodes over gRPC.
// It implements the NodeInspector, WalletGateway, ChannelGateway, GraphGateway, PaymentGateway and
// NodeAccessRevoker ports.
//
// The macaroon it authenticates with depends on the actor of the context: the admin one for the
// admin actor or without actor (system work), else the one baked for the user.
type Gateway struct {
	factory  GrpcClientFactory
	resolver ConnectionResolver
	// macaroons keeps those of the users; without it, they are refused.
	macaroons MacaroonStore
}

// GatewayOption configures optional behaviour of the Gateway.
type GatewayOption func(*Gateway)

var (
	_ port.NodeInspector  = (*Gateway)(nil)
	_ port.ChannelGateway = (*Gateway)(nil)
	_ port.GraphGateway   = (*Gateway)(nil)
	_ port.PaymentGateway = (*Gateway)(nil)
	_ port.WalletGateway  = (*Gateway)(nil)
)

func NewGateway(factory GrpcClientFactory, resolver ConnectionResolver, options ...GatewayOption) *Gateway {
	g := &Gateway{factory: factory, resolver: resolver}
	for _, option := range options {
		option(g)
	}
	return g
}

// open opens an authenticated connection to the node, with the macaroon of the actor of ctx.
func (g *Gateway) open(ctx context.Context, id domain.NodeID) (GrpcClient, error) {
	conn := g.resolver.Resolve(id)
	if actor, ok := domain.ActorFrom(ctx); ok && !actor.IsAdmin() {
		macaroon, err := g.userMacaroon(ctx, actor, id)
		if err != nil {
			return nil, err
		}
		conn.MacaroonPath, conn.Macaroon = "", macaroon
	}
	return g.dial(id, conn)
}

// openUnauthenticated opens a connection without a macaroon: LND serves State and WalletUnlocker
// before the wallet exists or is unlocked, when the admin macaroon is not written to disk yet.
func (g *Gateway) openUnauthenticated(id domain.NodeID) (GrpcClient, error) {
	conn := g.resolver.Resolve(id)
	conn.MacaroonPath = ""
	return g.dial(id, conn)
}

func (g *Gateway) dial(id domain.NodeID, conn NodeConnection) (GrpcClient, error) {
	client, err := g.factory.NewClient(conn)
	if err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to open dial with Node[%s]", id), err)
	}
	return client, nil
}

// ---------------- NodeInspector ----------------

func (g *Gateway) GetSummary(ctx context.Context, id domain.NodeID) (domain.NodeSummary, error) {
	resp, err := g.getInfo(ctx, id)
	if err != nil {
		return domain.NodeSummary{}, err
	}
	return domain.NodeSummary{ID: id, Alias: resp.GetAlias(), Color: resp.GetColor()}, nil
}

func (g *Gateway) GetWalletState(ctx context.Context, id domain.NodeID) (domain.WalletState, error) {
	client, err := g.openUnauthenticated(id)
	if err != nil {
		return "", err
	}
	defer client.Close()

	resp, err := client.GetStateClient().GetState(ctx, &lnrpc.GetStateRequest{})
	if err != nil {
		return "", exception.NewError(fmt.Sprintf("Unable to get wallet state of Node[%s]", id), err)
	}
	return toWalletState(resp.GetState()), nil
}

func toWalletState(s lnrpc.WalletState) domain.WalletState {
	switch s {
	case lnrpc.WalletState_NON_EXISTING:
		return domain.WalletNonExisting
	case lnrpc.WalletState_LOCKED:
		return domain.WalletLocked
	case lnrpc.WalletState_UNLOCKED:
		return domain.WalletUnlocked
	case lnrpc.WalletState_RPC_ACTIVE:
		return domain.WalletRPCActive
	case lnrpc.WalletState_SERVER_ACTIVE:
		return domain.WalletServerActive
	case lnrpc.WalletState_WAITING_TO_START:
		return domain.WalletWaitingToStart
	default:
		return domain.WalletUnknown
	}
}

func (g *Gateway) GetInfo(ctx context.Context, id domain.NodeID) (domain.NodeInfo, error) {
	resp, err := g.getInfo(ctx, id)
	if err != nil {
		return domain.NodeInfo{}, err
	}

	network := ""
	if chains := resp.GetChains(); len(chains) > 0 {
		network = chains[0].GetNetwork()
	}

	pubKey, err := domain.ParsePeerPubKey(resp.GetIdentityPubkey())
	if err != nil {
		pubKey = ""
	}

	return domain.NodeInfo{
		PubKey:              pubKey,
		Alias:               resp.GetAlias(),
		Color:               resp.GetColor(),
		NumPendingChannels:  resp.GetNumPendingChannels(),
		NumActiveChannels:   resp.GetNumActiveChannels(),
		NumInactiveChannels: resp.GetNumInactiveChannels(),
		NumPeers:            resp.GetNumPeers(),
		BlockHeight:         resp.GetBlockHeight(),
		Network:             network,
		URIs:                resp.GetUris(),
		SyncedToChain:       resp.GetSyncedToChain(),
		SyncedToGraph:       resp.GetSyncedToGraph(),
	}, nil
}

func (g *Gateway) getInfo(ctx context.Context, id domain.NodeID) (*lnrpc.GetInfoResponse, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	resp, err := client.GetLightningClient().GetInfo(ctx, &lnrpc.GetInfoRequest{})
	if err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to getInfo of Node[%s]", id), err)
	}
	return resp, nil
}

// UpdateAppearance changes the alias and the color in a single node announcement update.
// Sending the current values again is a success.
func (g *Gateway) UpdateAppearance(ctx context.Context, id domain.NodeID, alias, color string) error {
	client, err := g.open(ctx, id)
	if err != nil {
		return err
	}
	defer client.Close()

	_, err = client.GetPeersClient().UpdateNodeAnnouncement(ctx, &peersrpc.NodeAnnouncementUpdateRequest{Alias: alias, Color: color})
	if err != nil && !isNoAnnouncementChange(err) {
		return exception.NewError("cannot change the node announcement", err)
	}
	return nil
}

// isNoAnnouncementChange recognises the LND error text answered when no value differs
// from the current node announcement. LND gives it no dedicated gRPC code.
func isNoAnnouncementChange(err error) bool {
	return strings.Contains(status.Convert(err).Message(), "unable to detect any new values to update the node announcement")
}

// ---------------- WalletGateway ----------------

// Unlock decrypts the wallet of a node. The password is never put in an error or a log.
func (g *Gateway) Unlock(ctx context.Context, id domain.NodeID, password []byte) error {
	client, err := g.openUnauthenticated(id)
	if err != nil {
		return err
	}
	defer client.Close()

	if _, err = client.GetWalletUnlockerClient().UnlockWallet(ctx, &lnrpc.UnlockWalletRequest{WalletPassword: password}); err != nil {
		return toUnlockError(id, err)
	}
	return nil
}

// Create generates a seed and initialises the wallet with it and the password, with no aezeed
// passphrase. The admin macaroon in the response is discarded: LND writes it to disk, and the
// sidecars propagate it from there. Words and password never go into an error or a log.
func (g *Gateway) Create(ctx context.Context, id domain.NodeID, password []byte) (domain.RecoverySeed, error) {
	client, err := g.openUnauthenticated(id)
	if err != nil {
		return domain.RecoverySeed{}, err
	}
	defer client.Close()

	unlocker := client.GetWalletUnlockerClient()
	genSeedResp, err := unlocker.GenSeed(ctx, &lnrpc.GenSeedRequest{})
	if err != nil {
		return domain.RecoverySeed{}, exception.NewError(fmt.Sprintf("Unable to generate a seed for Node[%s]", id), err)
	}

	seed, err := domain.NewRecoverySeed(genSeedResp.GetCipherSeedMnemonic())
	if err != nil {
		return domain.RecoverySeed{}, exception.NewError(fmt.Sprintf("LND gave an unusable seed for Node[%s]", id), err)
	}

	_, err = unlocker.InitWallet(ctx, &lnrpc.InitWalletRequest{
		WalletPassword:     password,
		CipherSeedMnemonic: genSeedResp.GetCipherSeedMnemonic(),
		StatelessInit:      false,
	})
	if err != nil {
		return domain.RecoverySeed{}, toInitWalletError(id, err)
	}
	return seed, nil
}

// Restore initialises the wallet from the given seed, with no aezeed passphrase, and asks LND to
// scan the chain for its past funds. As in Create, the admin macaroon of the response is
// discarded. Words and password never go into an error or a log.
func (g *Gateway) Restore(ctx context.Context, id domain.NodeID, password []byte, seed domain.RecoverySeed, recoveryWindow int32) error {
	client, err := g.openUnauthenticated(id)
	if err != nil {
		return err
	}
	defer client.Close()

	words := seed.Words()
	_, err = client.GetWalletUnlockerClient().InitWallet(ctx, &lnrpc.InitWalletRequest{
		WalletPassword:     password,
		CipherSeedMnemonic: words,
		RecoveryWindow:     recoveryWindow,
		StatelessInit:      false,
	})
	if err == nil {
		return nil
	}
	// recognised before withholding: "wallet" and "exist" can be words of a seed
	if mapped := toInitWalletError(id, err); errors.Is(mapped, domain.ErrWalletAlreadyExists) {
		return mapped
	}
	return toInitWalletError(id, withoutSeedWords(err, words))
}

// withoutSeedWords replaces an LND error quoting a word of the seed, which LND does for a word it
// does not know. Both are cut the same way, so that a badly written word ("word," or "\"word") is
// recognised too.
func withoutSeedWords(err error, words []string) error {
	var secrets []string
	for _, word := range words {
		secrets = append(secrets, tokens(word)...)
	}
	for _, token := range tokens(status.Convert(err).Message()) {
		if slices.ContainsFunc(secrets, func(secret string) bool { return strings.EqualFold(secret, token) }) {
			return status.Error(status.Code(err), "LND error withheld: it may quote the recovery seed")
		}
	}
	return err
}

// tokens cuts a text into its runs of letters and digits.
func tokens(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// toInitWalletError maps the LND error text to the domain sentinel.
func toInitWalletError(id domain.NodeID, err error) error {
	msg := status.Convert(err).Message()
	if strings.Contains(msg, "wallet already exists") {
		return exception.NewError(fmt.Sprintf("Wallet of Node[%s] already exists", id), domain.ErrWalletAlreadyExists)
	}
	return exception.NewError(fmt.Sprintf("Unable to initialise wallet of Node[%s]", id), err)
}

// SubscribeState streams the wallet state (current one first) until ctx ends or the caller Closes it.
func (g *Gateway) SubscribeState(ctx context.Context, id domain.NodeID) (port.WalletStateStream, error) {
	client, err := g.openUnauthenticated(id)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	stream, err := client.GetStateClient().SubscribeState(ctx, &lnrpc.SubscribeStateRequest{})
	if err != nil {
		cancel()
		client.Close()
		return nil, exception.NewError(fmt.Sprintf("Unable to subscribe to the state of Node[%s]", id), err)
	}
	return &walletStateStream{stream: stream, client: client, cancel: cancel}, nil
}

// walletStateStream adapts the LND state stream to port.WalletStateStream.
type walletStateStream struct {
	stream grpc.ServerStreamingClient[lnrpc.SubscribeStateResponse]
	client GrpcClient
	cancel context.CancelFunc
}

func (s *walletStateStream) Recv() (domain.WalletState, error) {
	resp, err := s.stream.Recv()
	if err != nil {
		return "", err
	}
	return toWalletState(resp.GetState()), nil
}

func (s *walletStateStream) Close() error {
	s.cancel()
	return s.client.Close()
}

var _ port.WalletStateStream = (*walletStateStream)(nil)

// toUnlockError maps the LND error text (lnd v0.20) to the domain errors.
func toUnlockError(id domain.NodeID, err error) error {
	msg := status.Convert(err).Message()
	switch {
	case strings.Contains(msg, "invalid passphrase"):
		return exception.NewError(fmt.Sprintf("Wrong wallet password for Node[%s]", id), domain.ErrInvalidWalletPassword)
	case strings.Contains(msg, "already unlocked"):
		return exception.NewError(fmt.Sprintf("Wallet of Node[%s] is not locked", id), domain.ErrWalletNotLocked)
	case strings.Contains(msg, "wallet not found"):
		return exception.NewError(fmt.Sprintf("No wallet on Node[%s]", id), domain.ErrWalletNotCreated)
	default:
		return exception.NewError(fmt.Sprintf("Unable to unlock wallet of Node[%s]", id), err)
	}
}

// ---------------- ChannelGateway ----------------

func (g *Gateway) AddPeer(ctx context.Context, id domain.NodeID, peer domain.PeerAddress) error {
	client, err := g.open(ctx, id)
	if err != nil {
		return err
	}
	defer client.Close()

	_, err = client.GetLightningClient().ConnectPeer(ctx, &lnrpc.ConnectPeerRequest{
		Addr: &lnrpc.LightningAddress{Pubkey: peer.PubKey, Host: peer.Host},
		Perm: true,
	})
	if err != nil {
		return toDomainError("Error on adding a peer", err, connectPeerErrorRules)
	}
	return nil
}

// connectPeerErrorRules maps ConnectPeer error texts (lnd v0.20) to domain sentinels.
var connectPeerErrorRules = []lndErrorRule{
	{"already connected to peer", domain.ErrPeerAlreadyConnected},
	{"connection refused", domain.ErrPeerUnreachable},
	{"i/o timeout", domain.ErrPeerUnreachable},
	{"no route to host", domain.ErrPeerUnreachable},
	{"no such host", domain.ErrPeerUnreachable},
}

func (g *Gateway) OpenChannel(ctx context.Context, id domain.NodeID, peerPubKeyHex string, amountSat int64) error {
	client, err := g.open(ctx, id)
	if err != nil {
		return err
	}
	defer client.Close()

	pubkeyBytes, err := hex.DecodeString(peerPubKeyHex)
	if err != nil {
		return exception.NewError("Error on decode pubkeyHex", err)
	}

	// TODO @GoodToHave use OpenChannelSync return value for UI notification piping
	_, err = client.GetLightningClient().OpenChannelSync(ctx, &lnrpc.OpenChannelRequest{
		NodePubkey:         pubkeyBytes,
		LocalFundingAmount: amountSat,
		SatPerVbyte:        1, // fee on chain
		UseBaseFee:         true,
		BaseFee:            1000, // 1000 = 1 msat * 1000 = 1 sat
		UseFeeRate:         true,
		FeeRate:            1000, // nb sat by 1 000 000 of sat
	})
	if err != nil {
		return toDomainError("Error on opening a channel", err, openChannelErrorRules)
	}
	return nil
}

// openChannelErrorRules maps OpenChannelSync error texts (lnd v0.20) to domain sentinels.
var openChannelErrorRules = []lndErrorRule{
	{"not enough witness outputs", domain.ErrInsufficientFunds},
	{"is not online", domain.ErrPeerNotOnline},
}

func (g *Gateway) ListChannels(ctx context.Context, id domain.NodeID) ([]domain.Channel, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	wrap := func(err error) error {
		return exception.NewError(fmt.Sprintf("Unable to list channels of Node[%s]", id), err)
	}
	open, err := client.GetLightningClient().ListChannels(ctx, &lnrpc.ListChannelsRequest{})
	if err != nil {
		return nil, wrap(err)
	}
	pending, err := client.GetLightningClient().PendingChannels(ctx, &lnrpc.PendingChannelsRequest{})
	if err != nil {
		return nil, wrap(err)
	}

	channels := make([]domain.Channel, 0, len(open.GetChannels()))
	add := func(rawPoint, remote string, capacity, local, remoteBal int64, status domain.ChannelStatus) error {
		point, err := domain.ParseChannelPoint(rawPoint)
		if err != nil {
			return wrap(fmt.Errorf("malformed channel point %q: %w", rawPoint, err))
		}
		channels = append(channels, domain.Channel{Point: point, RemotePubKey: remote, CapacitySat: capacity,
			LocalBalanceSat: local, RemoteBalanceSat: remoteBal, Status: status})
		return nil
	}
	for _, c := range open.GetChannels() {
		status := domain.ChannelInactive
		if c.GetActive() {
			status = domain.ChannelActive
		}
		if err := add(c.GetChannelPoint(), c.GetRemotePubkey(), c.GetCapacity(), c.GetLocalBalance(), c.GetRemoteBalance(), status); err != nil {
			return nil, err
		}
	}
	addPending := func(c *lnrpc.PendingChannelsResponse_PendingChannel, status domain.ChannelStatus) error {
		return add(c.GetChannelPoint(), c.GetRemoteNodePub(), c.GetCapacity(), c.GetLocalBalance(), c.GetRemoteBalance(), status)
	}
	for _, c := range pending.GetPendingOpenChannels() {
		if err := addPending(c.GetChannel(), domain.ChannelPendingOpen); err != nil {
			return nil, err
		}
	}
	for _, c := range pending.GetWaitingCloseChannels() {
		if err := addPending(c.GetChannel(), domain.ChannelClosing); err != nil {
			return nil, err
		}
	}
	for _, c := range pending.GetPendingForceClosingChannels() {
		if err := addPending(c.GetChannel(), domain.ChannelForceClosing); err != nil {
			return nil, err
		}
	}
	return channels, nil
}

// DescribeGraph reads the channel graph the node knows, with its own private channels. A channel
// is inactive when a policy of it is disabled. Entries LND sends with an invalid key or channel
// point are skipped.
func (g *Gateway) DescribeGraph(ctx context.Context, id domain.NodeID) (domain.NetworkGraph, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return domain.NetworkGraph{}, err
	}
	defer client.Close()

	resp, err := client.GetLightningClient().DescribeGraph(ctx, &lnrpc.ChannelGraphRequest{IncludeUnannounced: true})
	if err != nil {
		return domain.NetworkGraph{}, exception.NewError(fmt.Sprintf("Unable to describe the graph of Node[%s]", id), err)
	}

	graph := domain.NetworkGraph{
		Nodes:    make([]domain.GraphNode, 0, len(resp.GetNodes())),
		Channels: make([]domain.GraphChannel, 0, len(resp.GetEdges())),
	}
	for _, n := range resp.GetNodes() {
		key, err := domain.ParsePeerPubKey(n.GetPubKey())
		if err != nil {
			log.Printf("[WARN] graph of Node[%s]: skipping a node with an invalid public key", id)
			continue
		}
		graph.Nodes = append(graph.Nodes, domain.GraphNode{PubKey: key, Alias: n.GetAlias(), Color: n.GetColor()})
	}
	for _, e := range resp.GetEdges() {
		point, errPoint := domain.ParseChannelPoint(e.GetChanPoint())
		node1, err1 := domain.ParsePeerPubKey(e.GetNode1Pub())
		node2, err2 := domain.ParsePeerPubKey(e.GetNode2Pub())
		if errPoint != nil || err1 != nil || err2 != nil {
			log.Printf("[WARN] graph of Node[%s]: skipping channel %d with an invalid point or key", id, e.GetChannelId())
			continue
		}
		status := domain.ChannelActive
		if e.GetNode1Policy().GetDisabled() || e.GetNode2Policy().GetDisabled() {
			status = domain.ChannelInactive
		}
		graph.Channels = append(graph.Channels, domain.GraphChannel{
			Point: point, Node1: node1, Node2: node2, CapacitySat: e.GetCapacity(), Status: status,
		})
	}
	return graph, nil
}

// CloseChannel requests the close and returns the closing txid from the first update of the stream.
// LND goes on with the close after the stream is cancelled.
func (g *Gateway) CloseChannel(ctx context.Context, id domain.NodeID, point domain.ChannelPoint, force bool) (string, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return "", err
	}
	defer client.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := client.GetLightningClient().CloseChannel(ctx, &lnrpc.CloseChannelRequest{
		ChannelPoint: &lnrpc.ChannelPoint{
			FundingTxid: &lnrpc.ChannelPoint_FundingTxidStr{FundingTxidStr: point.FundingTxID},
			OutputIndex: point.OutputIndex,
		},
		Force: force,
	})
	if err != nil {
		return "", exception.NewError("Error on closing the channel", err)
	}
	update, err := stream.Recv()
	if err != nil {
		return "", exception.NewError("Error on closing the channel", err)
	}
	switch u := update.GetUpdate().(type) {
	case *lnrpc.CloseStatusUpdate_ClosePending:
		return txidToString(u.ClosePending.GetTxid()), nil
	case *lnrpc.CloseStatusUpdate_ChanClose:
		return txidToString(u.ChanClose.GetClosingTxid()), nil
	default:
		return "", exception.NewError("Error on closing the channel", fmt.Errorf("unexpected close update %T", u))
	}
}

// txidToString converts raw hash bytes (internal order) to the usual reversed hex txid.
func txidToString(raw []byte) string {
	reversed := make([]byte, len(raw))
	for i, b := range raw {
		reversed[len(raw)-1-i] = b
	}
	return hex.EncodeToString(reversed)
}

// ---------------- PaymentGateway ----------------

// invoiceExpirySeconds is the lifetime of the invoices created by the playground (5 min).
const invoiceExpirySeconds = int64(300)

func (g *Gateway) CreateInvoice(ctx context.Context, id domain.NodeID, memo string, amountSat int64) (string, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return "", err
	}
	defer client.Close()

	invoice, err := client.GetLightningClient().AddInvoice(ctx, &lnrpc.Invoice{Expiry: invoiceExpirySeconds, Memo: memo, Value: amountSat})
	if err != nil {
		return "", exception.NewError("Error on creating invoice", err)
	}
	return invoice.PaymentRequest, nil
}

func (g *Gateway) PayInvoice(ctx context.Context, id domain.NodeID, paymentRequest string) (port.PaymentProgress, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return nil, err
	}

	feeLimitMsat := estimateFeeLimitMsat(ctx, client.GetRouterClient(), paymentRequest)

	// The payment outlives the request that started it: do not tie the stream to the request cancellation.
	stream, err := client.GetRouterClient().SendPaymentV2(context.WithoutCancel(ctx), &routerrpc.SendPaymentRequest{
		PaymentRequest: paymentRequest,
		FeeLimitMsat:   feeLimitMsat,
	})
	if err != nil {
		client.Close()
		return nil, toDomainError("Error on sending payment", err, paymentErrorRules)
	}
	return &paymentProgress{stream: stream, client: client}, nil
}

// paymentErrorRules maps SendPaymentV2/payment stream error texts (lnd v0.20) to domain sentinels.
var paymentErrorRules = []lndErrorRule{
	{"invoice expired", domain.ErrInvoiceExpired},
	{"invoice is already paid", domain.ErrInvoiceAlreadyPaid},
}

// estimateFeeLimitMsat calls EstimateRouteFee and applies a margin/fallback
func estimateFeeLimitMsat(ctx context.Context, client routerrpc.RouterClient, paymentRequest string) int64 {
	const fallbackMsat = int64(100000) // 100 sat

	feeResp, err := client.EstimateRouteFee(ctx, &routerrpc.RouteFeeRequest{PaymentRequest: paymentRequest})
	if err != nil {
		fmt.Println("EstimateRouteFee failed, using default fee limit (100 sat):", err)
		return fallbackMsat
	}

	// add a margin (20%) to the estimated routing fee
	feeLimitMsat := feeResp.RoutingFeeMsat + (feeResp.RoutingFeeMsat / 5)
	if feeLimitMsat == 0 {
		return fallbackMsat
	}
	return feeLimitMsat
}

// paymentProgress adapts the LND payment stream to port.PaymentProgress.
type paymentProgress struct {
	stream grpc.ServerStreamingClient[lnrpc.Payment]
	client GrpcClient
}

func (p *paymentProgress) Recv() (domain.PaymentUpdate, error) {
	payment, err := p.stream.Recv()
	if err != nil {
		if err == io.EOF {
			return domain.PaymentUpdate{}, err
		}
		return domain.PaymentUpdate{}, toDomainError("Error on receiving a payment update", err, paymentErrorRules)
	}
	return domain.PaymentUpdate{
		AmountSat:     payment.GetValueSat(),
		Status:        toPaymentStatus(payment.GetStatus()),
		FailureReason: toPaymentFailureReason(payment.GetFailureReason()),
	}, nil
}

// toPaymentFailureReason maps lnrpc.PaymentFailureReason_* to domain.PaymentFailureReason.
func toPaymentFailureReason(r lnrpc.PaymentFailureReason) domain.PaymentFailureReason {
	switch r {
	case lnrpc.PaymentFailureReason_FAILURE_REASON_TIMEOUT:
		return domain.FailureReasonTimeout
	case lnrpc.PaymentFailureReason_FAILURE_REASON_NO_ROUTE:
		return domain.FailureReasonNoRoute
	case lnrpc.PaymentFailureReason_FAILURE_REASON_ERROR:
		return domain.FailureReasonError
	case lnrpc.PaymentFailureReason_FAILURE_REASON_INCORRECT_PAYMENT_DETAILS:
		return domain.FailureReasonIncorrectPaymentData
	case lnrpc.PaymentFailureReason_FAILURE_REASON_INSUFFICIENT_BALANCE:
		return domain.FailureReasonInsufficientBalance
	case lnrpc.PaymentFailureReason_FAILURE_REASON_CANCELED:
		return domain.FailureReasonCanceled
	default:
		return domain.FailureReasonNone
	}
}

func (p *paymentProgress) Close() error { return p.client.Close() }

var _ port.PaymentProgress = (*paymentProgress)(nil)

func toPaymentStatus(s lnrpc.Payment_PaymentStatus) domain.PaymentStatus {
	switch s {
	case lnrpc.Payment_INITIATED:
		return domain.PaymentInitiated
	case lnrpc.Payment_IN_FLIGHT:
		return domain.PaymentInFlight
	case lnrpc.Payment_SUCCEEDED:
		return domain.PaymentSucceeded
	case lnrpc.Payment_FAILED:
		return domain.PaymentFailed
	default:
		return domain.PaymentUnknown
	}
}

// GetBalance reads the on-chain (WalletBalance) and channel (ChannelBalance) balances of a node.
func (g *Gateway) GetBalance(ctx context.Context, id domain.NodeID) (domain.Balance, error) {
	client, err := g.open(ctx, id)
	if err != nil {
		return domain.Balance{}, err
	}
	defer client.Close()

	lightning := client.GetLightningClient()
	wallet, err := lightning.WalletBalance(ctx, &lnrpc.WalletBalanceRequest{})
	if err != nil {
		return domain.Balance{}, exception.NewError(fmt.Sprintf("Unable to get balance of Node[%s]", id), err)
	}
	channels, err := lightning.ChannelBalance(ctx, &lnrpc.ChannelBalanceRequest{})
	if err != nil {
		return domain.Balance{}, exception.NewError(fmt.Sprintf("Unable to get balance of Node[%s]", id), err)
	}
	return domain.Balance{
		OnChain: domain.OnChainBalance{
			ConfirmedSat:      wallet.GetConfirmedBalance(),
			UnconfirmedSat:    wallet.GetUnconfirmedBalance(),
			LockedSat:         wallet.GetLockedBalance(),
			ReservedAnchorSat: wallet.GetReservedBalanceAnchorChan(),
		},
		Channels: domain.ChannelBalance{
			LocalSat:             satOf(channels.GetLocalBalance()),
			RemoteSat:            satOf(channels.GetRemoteBalance()),
			UnsettledLocalSat:    satOf(channels.GetUnsettledLocalBalance()),
			UnsettledRemoteSat:   satOf(channels.GetUnsettledRemoteBalance()),
			PendingOpenLocalSat:  satOf(channels.GetPendingOpenLocalBalance()),
			PendingOpenRemoteSat: satOf(channels.GetPendingOpenRemoteBalance()),
		},
	}, nil
}

// satOf returns the sat value of an LND amount; nil gives 0.
func satOf(a *lnrpc.Amount) int64 { return int64(a.GetSat()) }
