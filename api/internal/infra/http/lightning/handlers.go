package lightninghttp

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

func NewHandler(nodeService *application.NodeService, channelService *application.ChannelService, graphService *application.GraphService) *Handler {
	return &Handler{nodeService: nodeService, channelService: channelService, graphService: graphService}
}

type Handler struct {
	nodeService    *application.NodeService
	channelService *application.ChannelService
	graphService   *application.GraphService
}

// HandleChannelGraph draws the channel graph of the nodes the signed-in account may read. It takes
// no node parameter: the viewer decides which nodes are read.
func (h *Handler) HandleChannelGraph(response http.ResponseWriter, request *http.Request) {
	viewer := common.ViewerOf(request)
	graph, err := h.graphService.ChannelGraph(request.Context(), viewer)
	if err != nil {
		common.Fail(response, request, "Unable to read the channel graph.", err)
		return
	}

	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "channelGraph.gohtml", toChannelGraphView(graph, !viewer.HasNode()))
	} else {
		common.JSONResponse(response, toChannelGraphDTO(graph))
	}
}

// nodeIDFromRequest reads and validates the "id" parameter, and checks that the signed-in account
// may act on that node. It writes the error response when it returns false. Every node route goes
// through it.
func (h *Handler) nodeIDFromRequest(response http.ResponseWriter, request *http.Request, message string) (domain.NodeID, bool) {
	id, err := domain.ParseNodeID(request.FormValue("id"))
	if err != nil {
		common.FailCheck(response, request, message, nil)
		return "", false
	}
	if !common.ViewerOf(request).CanAccess(id) {
		common.Forbidden(response, "You cannot act on this node.")
		return "", false
	}
	return id, true
}

// errorMessageRule pairs a sentinel with the readable message shown for it. Checked in order
// with errors.Is, so the first match wins.
type errorMessageRule struct {
	sentinel error
	message  string
}

// errorMessages maps the domain sentinels a use case can answer with a readable message, instead
// of the generic 500. Only payments use the async (SSE) path; this table is for the synchronous
// HTTP responses.
var errorMessages = []errorMessageRule{
	{domain.ErrPeerUnreachable, "The peer could not be reached, check its URI."},
	{domain.ErrPeerAlreadyConnected, "Already connected to this peer."},
	{domain.ErrPeerNotOnline, "The peer is not connected, connect it first."},
	{domain.ErrInsufficientFunds, "Insufficient on-chain balance to open this channel."},
	{domain.ErrInvoiceExpired, "This invoice has expired."},
	{domain.ErrInvoiceAlreadyPaid, "This invoice is already paid."},
}

// userMessage looks up a readable message for err among errorMessages.
func userMessage(err error) (string, bool) {
	for _, rule := range errorMessages {
		if errors.Is(err, rule.sentinel) {
			return rule.message, true
		}
	}
	return "", false
}

// failUseCase answers with 400 for business validation errors (mapped to a readable message, or
// the generic one) and 500 for the others.
func failUseCase(response http.ResponseWriter, request *http.Request, message string, err error) {
	if mapped, ok := userMessage(err); ok {
		common.FailCheck(response, request, mapped, err)
		return
	}
	if errors.Is(err, domain.ErrInvalidPeerAddress) || errors.Is(err, domain.ErrInvalidAmount) {
		common.FailCheck(response, request, message, err)
		return
	}
	common.Fail(response, request, message, err)
}

// recipientFromRequest builds the recipient of the asynchronous follow-up notifications (the tab
// that sent the request, or its whole session without a tab id), as HandleMakePayment does.
func recipientFromRequest(response http.ResponseWriter, request *http.Request, message string) (domain.Recipient, bool) {
	recipient, err := domain.NewRecipient(common.SessionID(request.Context()), common.TabID(request))
	if err != nil {
		common.Fail(response, request, message, err)
		return domain.Recipient{}, false
	}
	return recipient, true
}

// HandleUnlockWallet unlocks the wallet of a node. The password is only read from the POST body
// (never the query string) and never logged.
func (h *Handler) HandleUnlockWallet(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	id, ok := h.nodeIDFromRequest(response, request, "Missing or invalid node id.")
	if !ok {
		return
	}
	recipient, ok := recipientFromRequest(response, request, "Unable to reach the LND node.")
	if !ok {
		return
	}

	err := h.nodeService.UnlockWallet(request.Context(), recipient, id, []byte(request.PostFormValue("password")))
	switch {
	case err == nil:
		if common.IsHTMX(request) {
			response.Header().Set("HX-Trigger", "wallet-unlocked")
			common.HTMXMessageOk(response, "Wallet unlocked, the node is starting.")
		} else {
			common.OkNoContent(response)
		}
	case errors.Is(err, domain.ErrWalletPasswordRequired):
		common.FailCheck(response, request, "Missing password", err)
	case errors.Is(err, domain.ErrInvalidWalletPassword):
		common.FailCheck(response, request, "Wrong wallet password.", err)
	case errors.Is(err, domain.ErrWalletNotLocked):
		common.FailCheck(response, request, "The wallet is not locked.", err)
	case errors.Is(err, domain.ErrWalletNotCreated):
		common.FailCheck(response, request, "No wallet on this node, create it first.", err)
	default:
		common.Fail(response, request, "Unable to reach the LND node.", err)
	}
}

// HandleCreateWallet creates the wallet of a node with no wallet yet and shows the recovery seed
// once. The password and the confirmation are only read from the POST body (never the query
// string) and never logged, nor is the seed. The response is never cached.
func (h *Handler) HandleCreateWallet(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	id, ok := h.nodeIDFromRequest(response, request, "Missing or invalid node id.")
	if !ok {
		return
	}
	recipient, ok := recipientFromRequest(response, request, "Unable to reach the LND node.")
	if !ok {
		return
	}

	seed, err := h.nodeService.CreateWallet(request.Context(), recipient, id,
		[]byte(request.PostFormValue("password")), []byte(request.PostFormValue("confirm")))
	switch {
	case err == nil:
		if common.IsHTMX(request) {
			response.Header().Set("HX-Trigger", "wallet-created")
			common.HTMXResponse(response, templates, "walletSeed.gohtml", walletSeedView{NodeID: id.String(), Words: seed.Words()})
		} else {
			common.JSONResponse(response, walletCreatedDTO{Mnemonic: seed.Words()})
		}
	default:
		failNewWallet(response, request, err)
	}
}

// failNewWallet answers a refused creation or restore of a wallet.
func failNewWallet(response http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrWalletPasswordRequired):
		common.FailCheck(response, request, "Missing password", err)
	case errors.Is(err, domain.ErrWalletPasswordTooShort):
		common.FailCheck(response, request, "The password is too short.", err)
	case errors.Is(err, domain.ErrWalletPasswordMismatch):
		common.FailCheck(response, request, "The confirmation does not match the password.", err)
	case errors.Is(err, domain.ErrWalletAlreadyExists):
		common.FailCheck(response, request, "This node already has a wallet.", err)
	case errors.Is(err, domain.ErrWalletMustBeRestored):
		common.FailCheck(response, request, "The wallet of this node is restored from the configured seed, on the \"Your node\" setup page.", err)
	case errors.Is(err, domain.ErrNoRecoverySeed):
		common.FailCheck(response, request, "No usable recovery seed is configured (BOOTSTRAP_WALLET_SEED).", err)
	default:
		common.Fail(response, request, "Unable to reach the LND node.", err)
	}
}

// HandleRestoreBootstrapWallet restores the wallet of the bootstrap node from the configured seed,
// whatever node the request names. The route is reserved to the admin. The password and the
// confirmation are only read from the POST body and never logged; the seed is never sent back.
func (h *Handler) HandleRestoreBootstrapWallet(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	recipient, ok := recipientFromRequest(response, request, "Unable to reach the LND node.")
	if !ok {
		return
	}

	err := h.nodeService.RestoreBootstrapWallet(request.Context(), recipient,
		[]byte(request.PostFormValue("password")), []byte(request.PostFormValue("confirm")))
	if err != nil {
		failNewWallet(response, request, err)
		return
	}
	if common.IsHTMX(request) {
		response.Header().Set("HX-Trigger", "wallet-created")
		common.HTMXMessageOk(response, "Wallet restored, the node is starting.")
	} else {
		common.OkNoContent(response)
	}
}

// get the list of node
func (h *Handler) HandleListOfNodes(response http.ResponseWriter, request *http.Request) {
	nodes, err := h.nodeService.ListNodes(request.Context(), common.ViewerOf(request))
	if err != nil {
		common.Fail(response, request, "Error on listing nodes", err)
		return
	}

	dtos := toNodeSummaryDTOs(nodes)
	if common.IsHTMX(request) {
		// "selected" is a UI-only input: the JSON output ignores it
		common.HTMXResponse(response, templates, "nodes.gohtml", nodesView{
			Selected:    request.URL.Query().Get("selected"),
			RestoreOnly: h.nodeService.RestoresOnly().String(),
			Nodes:       dtos,
		})
	} else {
		common.JSONResponse(response, dtos)
	}
}

// get the URI of the node
func (h *Handler) HandleShowUri(response http.ResponseWriter, request *http.Request) {
	id, ok := h.nodeIDFromRequest(response, request, "Pas d'id transmis")
	if !ok {
		return
	}

	uri, err := h.nodeService.GetURI(request.Context(), id)
	if err != nil {
		common.Fail(response, request, "Echec de la communication avec le noeud LND", err)
		return
	}

	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "uri.gohtml", uri)
	} else {
		common.JSONResponse(response, uri)
	}
}

// get the info of one Node
func (h *Handler) HandleNodeInfo(response http.ResponseWriter, request *http.Request) {
	id, ok := h.nodeIDFromRequest(response, request, "Pas d'id transmis")
	if !ok {
		return
	}

	info, err := h.nodeService.GetInfo(request.Context(), id)
	if err != nil {
		common.Fail(response, request, "Echec de la communication avec le noeud LND", err)
		return
	}

	dto := toNodeInfoDTO(info)
	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "nodeInfo.gohtml", nodeInfoView{NodeID: id.String(), Info: dto})
	} else {
		common.JSONResponse(response, dto)
	}
}

// Create a connexion to a new Peer
func (h *Handler) HandleAddPeer(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		http.Error(response, "Erreur de parsing", http.StatusBadRequest)
		return
	}

	id, ok := h.nodeIDFromRequest(response, request, "Pas d'id transmis")
	if !ok {
		return
	}

	if err := h.channelService.AddPeer(request.Context(), id, request.FormValue("uri")); err != nil {
		failUseCase(response, request, "Fail to add the peer.", err)
		return
	}

	if common.IsHTMX(request) {
		response.Header().Set("HX-Trigger", "peer-added")
		common.HTMXMessageOk(response, "Peer successfully added.")
	} else {
		common.OkNoContent(response)
	}
}

// create a channel
func (h *Handler) HandleOpenChannel(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Parse error", err)
		return
	}

	id, ok := h.nodeIDFromRequest(response, request, "Pas d'id transmis")
	if !ok {
		return
	}
	amount, err := strconv.ParseInt(request.FormValue("amount"), 10, 64)
	if err != nil {
		common.FailCheck(response, request, "Amount value incorrect", err)
		return
	}

	if err := h.channelService.OpenChannel(request.Context(), id, request.FormValue("pubKey"), amount); err != nil {
		failUseCase(response, request, "Fail to create the channel.", err)
		return
	}

	if common.IsHTMX(request) {
		response.Header().Set("HX-Trigger", "channel-opened")
		common.HTMXMessageOk(response, "Channel successfully created.")
	} else {
		common.OkNoContent(response)
	}
}

// Create an invoice
func (h *Handler) HandleCreateInvoice(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Parse error", err)
		return
	}

	id, ok := h.nodeIDFromRequest(response, request, "Pas d'id transmis")
	if !ok {
		return
	}
	amount, err := strconv.ParseInt(request.FormValue("amount"), 10, 64)
	if err != nil {
		common.FailCheck(response, request, "Amount value incorrect", err)
		return
	}

	paymentRequest, err := h.channelService.CreateInvoice(request.Context(), id, request.FormValue("memo"), amount)
	if err != nil {
		failUseCase(response, request, "Fail to create the invoice.", err)
		return
	}

	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "paymentRequest.gohtml", paymentRequest)
	} else {
		common.JSONResponse(response, paymentRequest)
	}
}

// Make the payment
func (h *Handler) HandleMakePayment(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Error parsing form", err)
		return
	}

	id, ok := h.nodeIDFromRequest(response, request, "Missing ID")
	if !ok {
		return
	}
	paymentRequest := request.FormValue("paymentRequest")
	if paymentRequest == "" {
		common.FailCheck(response, request, "Missing payment request", nil)
		return
	}

	// the updates go to the tab that pays, or to its whole browser session without a tab id
	recipient, err := domain.NewRecipient(common.SessionID(request.Context()), common.TabID(request))
	if err != nil {
		common.Fail(response, request, "Fail to pay the invoice.", err)
		return
	}

	// pay the invoice (async updates via SSE)
	if err := h.channelService.Pay(request.Context(), recipient, id, paymentRequest); err != nil {
		failUseCase(response, request, "Fail to pay the invoice.", err)
		return
	}

	// TODO have a streamId to return ?
	if common.IsHTMX(request) {
		common.HTMXMessageOk(response, "Processing in progress")
	} else {
		common.OkNoContent(response)
	}
}

// Update name of the node & color
func (h *Handler) HandleUpdateNodeAlias(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Parse error", err)
		return
	}

	alias := request.FormValue("alias")
	if alias == "" {
		common.FailCheck(response, request, "Missing alias", nil)
		return
	}
	color := request.FormValue("color")
	if color == "" {
		common.FailCheck(response, request, "Missing color", nil)
		return
	}
	id, ok := h.nodeIDFromRequest(response, request, "Missing ID")
	if !ok {
		return
	}

	if err := h.nodeService.UpdateAppearance(request.Context(), id, alias, color); err != nil {
		common.Fail(response, request, "Modifications fail.", err)
		return
	}

	if common.IsHTMX(request) {
		response.Header().Set("HX-Trigger", "alias-updated")
		common.HTMXMessageOk(response, "Modifications successfully applied.")
	} else {
		common.OkNoContent(response)
	}
}

// HandleListChannels lists the open and pending channels of a node.
func (h *Handler) HandleListChannels(response http.ResponseWriter, request *http.Request) {
	id, ok := h.nodeIDFromRequest(response, request, "Missing or invalid node id.")
	if !ok {
		return
	}

	channels, err := h.channelService.ListChannels(request.Context(), id)
	if err != nil {
		common.Fail(response, request, "Unable to list the channels.", err)
		return
	}

	dtos := toChannelDTOs(channels)
	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "channels.gohtml", channelsView{NodeID: id.String(), Channels: dtos})
	} else {
		common.JSONResponse(response, dtos)
	}
}

// HandleGetBalance returns the on-chain and channel balances of a node.
func (h *Handler) HandleGetBalance(response http.ResponseWriter, request *http.Request) {
	id, ok := h.nodeIDFromRequest(response, request, "Missing or invalid node id.")
	if !ok {
		return
	}

	balance, err := h.nodeService.GetBalance(request.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrWalletNotReady) {
			common.FailCheck(response, request, "The wallet is not unlocked.", err)
			return
		}
		common.Fail(response, request, "Unable to get the balance.", err)
		return
	}

	dto := toBalanceDTO(balance)
	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "balance.gohtml", dto)
	} else {
		common.JSONResponse(response, dto)
	}
}

// HandleCloseChannel closes a channel, cooperatively by default or by force with force=true.
func (h *Handler) HandleCloseChannel(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	id, ok := h.nodeIDFromRequest(response, request, "Missing or invalid node id.")
	if !ok {
		return
	}
	force := false
	if raw := request.FormValue("force"); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			common.FailCheck(response, request, "Invalid force value.", err)
			return
		}
		force = parsed
	}

	txid, err := h.channelService.CloseChannel(request.Context(), id, request.FormValue("channelPoint"), force)
	switch {
	case err == nil:
		if common.IsHTMX(request) {
			response.Header().Set("HX-Trigger", "channel-closed")
			common.HTMXMessageOk(response, "Channel closing, tx "+truncate(txid, 8))
		} else {
			common.JSONResponse(response, closeChannelDTO{ClosingTxID: txid})
		}
	case errors.Is(err, domain.ErrInvalidChannelPoint):
		common.FailCheck(response, request, "Invalid channel point.", err)
	case errors.Is(err, domain.ErrChannelNotFound):
		common.FailCheck(response, request, "Channel not found.", err)
	case errors.Is(err, domain.ErrChannelNotClosable):
		common.FailCheck(response, request, "This channel cannot be closed.", err)
	case errors.Is(err, domain.ErrChannelPeerOffline):
		common.FailCheck(response, request, "The peer is offline, use force close.", err)
	default:
		common.Fail(response, request, "Unable to close the channel.", err)
	}
}

// HandleListPeerLabels lists the labels of the peers, for every signed-in account. The HTML answer
// is the options of the datalist offering the labelled peers.
func (h *Handler) HandleListPeerLabels(response http.ResponseWriter, request *http.Request) {
	labels, err := h.channelService.ListPeerLabels(request.Context())
	if err != nil {
		common.Fail(response, request, "Unable to list the peer labels.", err)
		return
	}

	dtos := toPeerLabelDTOs(labels)
	if common.IsHTMX(request) {
		common.HTMXResponse(response, templates, "peerOptions.gohtml", dtos)
	} else {
		common.JSONResponse(response, dtos)
	}
}

// HandleSetPeerLabel names a peer, or renames it. The route is reserved to the admin.
func (h *Handler) HandleSetPeerLabel(response http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}

	err := h.channelService.SetPeerLabel(request.Context(), request.PostFormValue("pubKey"), request.PostFormValue("label"))
	h.answerPeerLabelChange(response, request, err, "Peer label saved.", "Unable to save the peer label.")
}

// HandleRemovePeerLabel removes the label of a peer. The route is reserved to the admin.
func (h *Handler) HandleRemovePeerLabel(response http.ResponseWriter, request *http.Request) {
	// ParseForm ignores the body of a DELETE, where htmx puts the fields
	body, err := io.ReadAll(http.MaxBytesReader(response, request.Body, maxFormBytes))
	if err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		common.FailCheck(response, request, "Invalid request.", nil)
		return
	}
	pubKey := form.Get("pubKey")
	if pubKey == "" {
		pubKey = request.URL.Query().Get("pubKey")
	}

	err = h.channelService.RemovePeerLabel(request.Context(), pubKey)
	h.answerPeerLabelChange(response, request, err, "Peer label removed.", "Unable to remove the peer label.")
}

// maxFormBytes bounds the body read by the handlers parsing it themselves.
const maxFormBytes = 4096

func (h *Handler) answerPeerLabelChange(response http.ResponseWriter, request *http.Request, err error, okMessage, failMessage string) {
	switch {
	case err == nil:
		if common.IsHTMX(request) {
			response.Header().Set("HX-Trigger", "peer-labels-changed")
			common.HTMXMessageOk(response, okMessage)
		} else {
			common.OkNoContent(response)
		}
	case errors.Is(err, domain.ErrInvalidPeerPubKey):
		common.FailCheck(response, request, "The public key must be 66 hexadecimal characters.", err)
	case errors.Is(err, domain.ErrInvalidPeerLabel):
		common.FailCheck(response, request, "The label must have 1 to 64 characters, without control characters.", err)
	default:
		common.Fail(response, request, failMessage, err)
	}
}
