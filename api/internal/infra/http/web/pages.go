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

// HandlePersonPage renders the person page (full page or HTMX body).
func (h *Handler) HandlePersonPage(w http.ResponseWriter, r *http.Request) {
	RenderPage(w, r, Page{Title: "Person", ActivePage: PagePerson}, templates, "personPage.gohtml", nil)
}

// HandleNodePanel renders the panel of a node: the full panel when it is usable, otherwise a
// blocked panel with the right call to action. It makes one status read (GetAvailability).
func (h *Handler) HandleNodePanel(w http.ResponseWriter, r *http.Request) {
	id, err := domain.ParseNodeID(r.FormValue("id"))
	if err != nil {
		common.FailCheck(w, r, "Missing or invalid node id.", nil)
		return
	}
	availability := h.nodeService.GetAvailability(r.Context(), id)
	w.Header().Set("HX-Trigger-After-Swap", "node-selected")
	common.HTMXResponse(w, templates, "nodePanel.gohtml", nodePanelView{ID: id.String(), Availability: string(availability)})
}

// nodePanelView is the model of the nodePanel template.
type nodePanelView struct {
	ID           string
	Availability string
}
