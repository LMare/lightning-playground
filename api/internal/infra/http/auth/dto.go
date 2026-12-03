package authhttp

import (
	"fmt"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
)

// accountDTO is an account as sent to a client: never its password hash.
type accountDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	NodeID   string `json:"nodeId"`
	Email    string `json:"email,omitempty"`
}

func toAccountDTOs(accounts []domain.Account) []accountDTO {
	dtos := make([]accountDTO, 0, len(accounts))
	for _, a := range accounts {
		dtos = append(dtos, accountDTO{ID: a.ID, Username: string(a.Username), Role: string(a.Role), NodeID: a.NodeID, Email: string(a.Email)})
	}
	return dtos
}

// accountsView is the model of the accounts template.
type accountsView struct {
	Accounts []accountDTO
	// FreshNodes are the free nodes without a wallet; UsedNodes the free ones that hold one, or
	// do not answer.
	FreshNodes []string
	UsedNodes  []string
	Pool       poolView
}

// poolView is the node pool as the accounts template shows it.
type poolView struct {
	Count, Max int
	Starting   []string
	// StartingQuery is the starting nodes as the poll sends them back.
	StartingQuery string
	// Add is true when a node can be added now; Reason says why not otherwise.
	Add    bool
	Reason string
}

func toPoolView(p domain.NodePool) poolView {
	view := poolView{
		Count: p.Count, Max: p.Max, Starting: p.Starting,
		StartingQuery: strings.Join(p.Starting, ","),
		Add:           p.Provisioning == domain.ProvisioningAvailable,
	}
	switch p.Provisioning {
	case domain.ProvisioningUnsupported:
		view.Reason = "Nodes are fixed on docker compose (lnd-0, lnd-1): none can be added."
	case domain.ProvisioningLimitReached:
		view.Reason = fmt.Sprintf("Limit of %d nodes reached (MAX_LND_NODES).", p.Max)
	case domain.ProvisioningStarting:
		view.Reason = "Wait until " + strings.Join(p.Starting, ", ") + " is ready."
	case domain.ProvisioningUnavailable:
		view.Reason = "The platform does not answer: no node can be added now."
	}
	return view
}
