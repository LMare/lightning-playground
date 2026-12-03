package application

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"slices"
	"strings"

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

	// mailer is nil when mail is disabled.
	mailer  port.Mailer
	tokens  port.TokenRepository
	baseURL string
}

// WithMailer lets the admin invite users by email: links are built on baseURL.
func WithMailer(mailer port.Mailer, tokens port.TokenRepository, baseURL string) AccountOption {
	return func(s *AccountService) {
		s.mailer = mailer
		s.tokens = tokens
		s.baseURL = baseURL
	}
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
	return s.CreateUserWithEmail(ctx, actor, username, "", password, confirmation, nodeID)
}

// CreateUserWithEmail creates a user with an email. With an empty password it is an invitation:
// the account gets a password nobody knows, and a mail carries the link where the user chooses
// theirs (domain.ErrMailDisabled when mail is not configured, and then nothing is created). A
// password with an email only stores the email. When the mail cannot be sent the account stays,
// the error is returned and the admin can resend the invitation.
func (s *AccountService) CreateUserWithEmail(ctx context.Context, actor domain.Principal, username, rawEmail, password, confirmation, nodeID string) (domain.Account, error) {
	if !actor.IsAdmin() {
		return domain.Account{}, domain.ErrForbidden
	}
	name, err := domain.ParseUsername(username)
	if err != nil {
		return domain.Account{}, err
	}
	var email domain.Email
	if strings.TrimSpace(rawEmail) != "" {
		if email, err = domain.ParseEmail(rawEmail); err != nil {
			return domain.Account{}, err
		}
	}
	invitation := email != "" && password == "" && confirmation == ""
	if invitation && s.mailer == nil {
		return domain.Account{}, domain.ErrMailDisabled
	}
	if !invitation {
		if err := domain.ValidateNewPassword([]byte(password), []byte(confirmation)); err != nil {
			return domain.Account{}, err
		}
	}
	if err := s.checkNode(nodeID); err != nil {
		return domain.Account{}, err
	}
	secret := []byte(password)
	if invitation {
		// nobody knows these bytes: the account cannot be opened before the link is used
		secret = make([]byte, 32)
		rand.Read(secret) // never returns an error
	}
	hash, err := s.hasher.Hash(secret)
	if err != nil {
		return domain.Account{}, err
	}
	account, err := s.accounts.Create(ctx, domain.Account{
		Username:     name,
		Role:         domain.RoleUser,
		NodeID:       nodeID,
		Email:        email,
		PasswordHash: hash,
		CreatedAt:    s.clock.Now(),
	})
	if err != nil || !invitation {
		return account, err
	}
	if err := s.sendInvitation(ctx, account); err != nil {
		return domain.Account{}, err
	}
	return account, nil
}

// ResendInvite mails a new link to the email of the account, which revokes the previous one.
// domain.ErrNoEmail when the account has none, domain.ErrMailDisabled without a mailer.
func (s *AccountService) ResendInvite(ctx context.Context, actor domain.Principal, accountID string) error {
	if !actor.IsAdmin() {
		return domain.ErrForbidden
	}
	if accountID == "" {
		return domain.ErrAccountNotFound
	}
	if s.mailer == nil {
		return domain.ErrMailDisabled
	}
	account, err := s.accounts.FindByID(ctx, accountID)
	if err != nil {
		return err
	}
	if account.Email == "" {
		return domain.ErrNoEmail
	}
	return s.sendInvitation(ctx, account)
}

// sendInvitation stores a new invite token of the account and mails its link.
func (s *AccountService) sendInvitation(ctx context.Context, account domain.Account) error {
	token, err := issueToken(ctx, s.tokens, s.clock, account.ID, domain.TokenInvite, domain.InviteTTL)
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, port.Message{
		To:      string(account.Email),
		Subject: "Your Lightning Playground invitation",
		Body: "You are invited to Lightning Playground.\n\nOpen this link to choose your password:\n" +
			setPasswordLink(s.baseURL, token) + "\n",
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
