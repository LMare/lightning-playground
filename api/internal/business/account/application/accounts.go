package application

import (
	"context"
	"slices"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// AccountService is the administration of the accounts. Every use case is reserved to the admin
// (domain.ErrForbidden otherwise).
type AccountService struct {
	accounts port.AccountRepository
	hasher   port.PasswordHasher
	clock    port.Clock
	nodes    port.NodeCatalog
}

// NewAccountService builds the account administration use cases.
func NewAccountService(accounts port.AccountRepository, hasher port.PasswordHasher, clock port.Clock, nodes port.NodeCatalog) *AccountService {
	return &AccountService{accounts: accounts, hasher: hasher, clock: clock, nodes: nodes}
}

// ListAccounts returns every account.
func (s *AccountService) ListAccounts(ctx context.Context, actor domain.Principal) ([]domain.Account, error) {
	if !actor.IsAdmin() {
		return nil, domain.ErrForbidden
	}
	return s.accounts.FindAll(ctx)
}

// FreeNodes returns the existing nodes assigned to no account.
func (s *AccountService) FreeNodes(ctx context.Context, actor domain.Principal) ([]string, error) {
	accounts, err := s.ListAccounts(ctx, actor)
	if err != nil {
		return nil, err
	}
	ids, err := s.nodes.GetNodesIds()
	if err != nil {
		return nil, err
	}
	var free []string
	for _, id := range ids {
		if !slices.ContainsFunc(accounts, func(a domain.Account) bool { return a.NodeID == id }) {
			free = append(free, id)
		}
	}
	return free, nil
}

// CreateUser creates an account with the user role, and optionally a node ("" for none).
func (s *AccountService) CreateUser(ctx context.Context, actor domain.Principal, username, password, confirmation, nodeID string) (domain.Account, error) {
	if !actor.IsAdmin() {
		return domain.Account{}, domain.ErrForbidden
	}
	name, err := domain.ParseUsername(username)
	if err != nil {
		return domain.Account{}, err
	}
	if err := domain.ValidateNewPassword([]byte(password), []byte(confirmation)); err != nil {
		return domain.Account{}, err
	}
	if err := s.checkNode(nodeID); err != nil {
		return domain.Account{}, err
	}
	hash, err := s.hasher.Hash([]byte(password))
	if err != nil {
		return domain.Account{}, err
	}
	return s.accounts.Create(ctx, domain.Account{
		Username:     name,
		Role:         domain.RoleUser,
		NodeID:       nodeID,
		PasswordHash: hash,
		CreatedAt:    s.clock.Now(),
	})
}

// AssignNode gives a node to an account; "" takes its node away. The node of the admin, given by
// the setup, never changes (domain.ErrAdminNodeFixed): it receives the mining rewards and must not
// become free for a user.
func (s *AccountService) AssignNode(ctx context.Context, actor domain.Principal, accountID, nodeID string) error {
	if !actor.IsAdmin() {
		return domain.ErrForbidden
	}
	if accountID == "" {
		return domain.ErrAccountNotFound
	}
	account, err := s.accounts.FindByID(ctx, accountID)
	if err != nil {
		return err
	}
	if account.Role == domain.RoleAdmin {
		return domain.ErrAdminNodeFixed
	}
	if err := s.checkNode(nodeID); err != nil {
		return err
	}
	return s.accounts.AssignNode(ctx, accountID, nodeID)
}

// checkNode accepts no node, or an existing one.
func (s *AccountService) checkNode(nodeID string) error {
	if nodeID == "" {
		return nil
	}
	ids, err := s.nodes.GetNodesIds()
	if err != nil {
		return err
	}
	if !slices.Contains(ids, nodeID) {
		return domain.ErrUnknownNode
	}
	return nil
}
