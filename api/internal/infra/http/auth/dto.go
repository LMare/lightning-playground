package authhttp

import "github.com/Lmare/lightning-playground/api/internal/business/account/domain"

// accountDTO is an account as sent to a client: never its password hash.
type accountDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	NodeID   string `json:"nodeId"`
}

func toAccountDTOs(accounts []domain.Account) []accountDTO {
	dtos := make([]accountDTO, 0, len(accounts))
	for _, a := range accounts {
		dtos = append(dtos, accountDTO{ID: a.ID, Username: string(a.Username), Role: string(a.Role), NodeID: a.NodeID})
	}
	return dtos
}

// accountsView is the model of the accounts template.
type accountsView struct {
	Accounts  []accountDTO
	FreeNodes []string
}
