package web

import (
	"net/http"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

type Handler struct {
	nodeService *application.NodeService
}

func NewHandler(nodeService *application.NodeService) *Handler {
	return &Handler{nodeService: nodeService}
}

// HandleHome renders the hello page.
func (h *Handler) HandleHome(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Hello", ActivePage: PageHello}, templates, "hello.gohtml", nil)
}

// HandleNodePage renders the node page (full page or HTMX body).
func (h *Handler) HandleNodePage(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Node", ActivePage: PageNode}, templates, "nodePage.gohtml", nil)
}

// HandleGraphPage renders the channel graph page; the graph itself is a fragment it loads.
func (h *Handler) HandleGraphPage(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Channel graph", ActivePage: PageGraph}, templates, "graphPage.gohtml", nil)
}

// HandleAccountPage renders the page of the signed-in account (password change).
func (h *Handler) HandleAccountPage(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Account", ActivePage: PageAccount}, templates, "accountPage.gohtml", nil)
}

// HandleAdminUsersPage renders the user administration page. The route is reserved to the admin.
func (h *Handler) HandleAdminUsersPage(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Users", ActivePage: PageUsers}, templates, "adminUsersPage.gohtml", nil)
}

// HandleSetupNodePage renders the page following the setup, about the bootstrap node only: what is
// left to do to use its wallet. The route is reserved to the admin.
func (h *Handler) HandleSetupNodePage(w http.ResponseWriter, r *http.Request) {
	status, err := h.nodeService.BootstrapStatus(r.Context())
	if err != nil {
		// the view then has no node, and the page says why
		common.LogException(err)
	}
	RenderPage(w, r, Page{Title: "Your node", ActivePage: PageNode}, templates, "setupNodePage.gohtml", setupNodeView{
		NodeID:         status.Node.String(),
		Availability:   string(status.Availability),
		SeedConfigured: status.SeedConfigured,
		SeedUsable:     status.SeedUsable,
		BalanceKnown:   status.BalanceKnown,
		ConfirmedSat:   status.ConfirmedSat,
		RewardsMissing: status.RewardsMissing,
	})
}

// setupNodeView is the model of the setupNodePage template.
type setupNodeView struct {
	NodeID         string
	Availability   string
	SeedConfigured bool
	SeedUsable     bool
	BalanceKnown   bool
	ConfirmedSat   int64
	RewardsMissing bool
}

// HandleNodePanel renders the panel of a node: the full panel when it is usable, otherwise a
// blocked panel with the right call to action. It makes one status read (GetAvailability).
func (h *Handler) HandleNodePanel(w http.ResponseWriter, r *http.Request) {
	id, err := domain.ParseNodeID(r.FormValue("id"))
	if err != nil {
		common.FailCheck(w, r, "Missing or invalid node id.", nil)
		return
	}
	if !common.ViewerOf(r).CanAccess(id) {
		common.Forbidden(w, "You cannot act on this node.")
		return
	}
	availability := h.nodeService.GetAvailability(r.Context(), id)
	principal, _ := common.PrincipalFrom(r.Context())
	w.Header().Set("HX-Trigger-After-Swap", "node-selected")
	common.HTMXResponse(w, templates, "nodePanel.gohtml", nodePanelView{
		IsAdmin:      principal.IsAdmin(),
		ID:           id.String(),
		Availability: string(availability),
		RestoreOnly:  h.nodeService.RestoresOnly() == id,
	})
}

// nodePanelView is the model of the nodePanel template.
type nodePanelView struct {
	// IsAdmin: the account may name the peers.
	IsAdmin      bool
	ID           string
	Availability string
	// RestoreOnly: the wallet of the node is not created here but restored on /setup/node.
	RestoreOnly bool
}
