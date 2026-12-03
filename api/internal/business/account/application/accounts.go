package application

import (
	"context"
	"errors"
	"log"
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

	provisioner port.NodeProvisioner
	maxNodes    int
}

// AccountOption changes an AccountService.
type AccountOption func(*AccountService)

// WithNodeProvisioner lets the admin add nodes to the platform, up to max nodes in total.
func WithNodeProvisioner(p port.NodeProvisioner, max int) AccountOption {
	return func(s *AccountService) {
		s.provisioner = p
		s.maxNodes = max
	}
}

// unsupportedProvisioner is used when the platform has fixed nodes.
type unsupportedProvisioner struct{}

func (unsupportedProvisioner) Requested(context.Context) ([]string, error) {
	return nil, domain.ErrProvisioningUnsupported
}

func (unsupportedProvisioner) AddNode(context.Context, int) (string, error) {
	return "", domain.ErrProvisioningUnsupported
}

// NewAccountService builds the account administration use cases. Without WithNodeProvisioner,
// no node can be added.
func NewAccountService(accounts port.AccountRepository, hasher port.PasswordHasher, clock port.Clock, nodes port.NodeCatalog, options ...AccountOption) *AccountService {
	s := &AccountService{accounts: accounts, hasher: hasher, clock: clock, nodes: nodes, provisioner: unsupportedProvisioner{}}
	for _, option := range options {
		option(s)
	}
	return s
}

// NodePool describes the nodes: the free ones, the ones starting, and whether one can be added.
// A platform that does not answer does not fail the call: the state is "unavailable".
func (s *AccountService) NodePool(ctx context.Context, actor domain.Principal) (domain.NodePool, error) {
	free, err := s.FreeNodes(ctx, actor)
	if err != nil {
		return domain.NodePool{}, err
	}
	ids, err := s.nodes.GetNodesIds()
	if err != nil {
		return domain.NodePool{}, err
	}
	pool := domain.NodePool{Free: free, Count: len(ids), Max: s.maxNodes}
	requested, err := s.provisioner.Requested(ctx)
	switch {
	case errors.Is(err, domain.ErrProvisioningUnsupported):
		pool.Provisioning = domain.ProvisioningUnsupported
		return pool, nil
	case err != nil:
		log.Printf("[ERROR] cannot list the requested nodes: %v", err)
		pool.Provisioning = domain.ProvisioningUnavailable
		return pool, nil
	}
	pool.Count = len(requested)
	pool.Starting = startingNodes(requested, ids)
	switch {
	case len(pool.Starting) > 0:
		pool.Provisioning = domain.ProvisioningStarting
	case len(requested) >= s.maxNodes:
		pool.Provisioning = domain.ProvisioningLimitReached
	default:
		pool.Provisioning = domain.ProvisioningAvailable
	}
	return pool, nil
}

// startingNodes are the requested nodes that no one lists yet.
func startingNodes(requested, listed []string) []string {
	var starting []string
	for _, id := range requested {
		if !slices.Contains(listed, id) {
			starting = append(starting, id)
		}
	}
	return starting
}

// AddNode asks the platform for one more node and returns its id. It is refused while a node
// requested earlier is still starting, which makes a second click a no-op.
// domain.ErrNodeStarting, domain.ErrNodeLimitReached, domain.ErrProvisioningConflict (another
// instance asked at the same time) and domain.ErrProvisioningUnsupported are the refusals.
func (s *AccountService) AddNode(ctx context.Context, actor domain.Principal) (string, error) {
	if !actor.IsAdmin() {
		return "", domain.ErrForbidden
	}
	requested, err := s.provisioner.Requested(ctx)
	if err != nil {
		return "", err
	}
	ids, err := s.nodes.GetNodesIds()
	if err != nil {
		return "", err
	}
	if len(startingNodes(requested, ids)) > 0 {
		return "", domain.ErrNodeStarting
	}
	if len(requested) >= s.maxNodes {
		return "", domain.ErrNodeLimitReached
	}
	id, err := s.provisioner.AddNode(ctx, len(requested))
	if err != nil {
		return "", err
	}
	log.Printf("[INFO] node %s requested by %s", id, actor.Username)
	return id, nil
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
