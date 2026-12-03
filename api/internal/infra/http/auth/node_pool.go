package authhttp

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	lightningdomain "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

// NodeStates tells the wallet state of the nodes, to tell a fresh node from one that holds the
// wallet of a former owner. It belongs to the lightning context, like NodeAccess.
type NodeStates interface {
	ListNodes(ctx context.Context, viewer lightningdomain.Viewer) ([]lightningdomain.NodeSummary, error)
}

// nodeRefusals are the node pool refusals, with their status and readable message.
var nodeRefusals = []struct {
	sentinel error
	status   int
	message  string
}{
	{domain.ErrNodeStarting, http.StatusConflict, "A node is still starting: wait until it is ready."},
	{domain.ErrProvisioningConflict, http.StatusConflict, "Another request is already adding a node."},
	{domain.ErrNodeLimitReached, http.StatusConflict, "The limit of nodes is reached."},
	{domain.ErrProvisioningUnsupported, http.StatusNotImplemented, "Nodes are fixed on this platform: none can be added."},
}

// poolDTO is the node pool as sent to a client.
type poolDTO struct {
	Count        int      `json:"count"`
	Max          int      `json:"max"`
	Free         []string `json:"free"`
	Starting     []string `json:"starting"`
	Provisioning string   `json:"provisioning"`
}

func toPoolDTO(p domain.NodePool) poolDTO {
	return poolDTO{
		Count: p.Count, Max: p.Max,
		Free:         nonNil(p.Free),
		Starting:     nonNil(p.Starting),
		Provisioning: string(p.Provisioning),
	}
}

func nonNil(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}

// HandleNodePool tells the nodes of the platform. For htmx it is the poll of the page: it answers
// nothing, and triggers the reload of the accounts once the nodes the page showed as starting
// are not the starting ones any more.
func (h *Handler) HandleNodePool(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	pool, err := h.accounts.NodePool(r.Context(), principal)
	if err != nil {
		failAction(w, r, "Unable to read the nodes.", err)
		return
	}
	if !common.IsHTMX(r) {
		common.JSONResponse(w, toPoolDTO(pool))
		return
	}
	w.Header().Add("Vary", "HX-Request")
	var shown []string
	if raw := r.URL.Query().Get("starting"); raw != "" {
		shown = strings.Split(raw, ",")
	}
	if !sameSet(shown, pool.Starting) {
		w.Header().Set("HX-Trigger", "accounts-changed")
	}
	common.OkNoContent(w)
}

// HandleAddNode asks the platform for a new node. The node is starting: it is usable once listed.
func (h *Handler) HandleAddNode(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	id, err := h.accounts.AddNode(r.Context(), principal)
	if err != nil {
		failNodeAction(w, r, err)
		return
	}
	if common.IsHTMX(r) {
		w.Header().Set("HX-Trigger", "accounts-changed")
		common.HTMXMessageOk(w, "Node "+id+" is starting.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Add("Vary", "HX-Request")
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(map[string]string{"nodeId": id, "state": "starting"}); err != nil {
		log.Printf("[ERROR] writing the added node: %v", err)
	}
}

// failNodeAction answers a refused node request: the status and reason of a pool refusal, else a
// generic failure that does not tell the cause.
func failNodeAction(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, domain.ErrForbidden) {
		common.Forbidden(w, "Reserved to the admin.")
		return
	}
	for _, refusal := range nodeRefusals {
		if errors.Is(err, refusal.sentinel) {
			common.LogException(err)
			if common.IsHTMX(r) {
				common.HtmxMessageKo(w, refusal.message)
			} else {
				w.Header().Add("Vary", "HX-Request")
				http.Error(w, refusal.message, refusal.status)
			}
			return
		}
	}
	common.Fail(w, r, "Unable to add a node.", err)
}

// sameSet compares two lists of ids, whatever their order.
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
}

// splitFreeNodes tells the free nodes with no wallet, offered first, from those holding a wallet
// (or that do not answer): a former owner's funds may be there.
func (h *Handler) splitFreeNodes(ctx context.Context, free []string) (fresh, used []string) {
	states := map[string]lightningdomain.WalletState{}
	summaries, err := h.states.ListNodes(ctx, lightningdomain.AdminViewer())
	if err != nil {
		log.Printf("[WARN] wallet states of the free nodes unknown: %v", err)
	}
	for _, s := range summaries {
		states[s.ID.String()] = s.WalletState
	}
	for _, id := range free {
		if states[id] == lightningdomain.WalletNonExisting {
			fresh = append(fresh, id)
		} else {
			used = append(used, id)
		}
	}
	return fresh, used
}
