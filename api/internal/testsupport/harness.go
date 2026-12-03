package testsupport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"

	config "github.com/Lmare/lightning-playground"
	"github.com/Lmare/lightning-playground/api/internal/bootstrap"
	accountapp "github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	accountport "github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/Lmare/lightning-playground/api/internal/infra/crypto"
	"github.com/Lmare/lightning-playground/api/internal/infra/fixednodes"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"golang.org/x/crypto/bcrypt"
)

// Credentials of the admin created by CompleteSetup.
const (
	AdminUsername = "admin"
	AdminPassword = "H4rness-Admin-Passw0rd"
)

// harnessPassword is the password of the accounts created by LoginAs.
const harnessPassword = "H4rness-User-Passw0rd"

// TestHarness holds components for testing the application, such as the router and mock repositories.
type TestHarness struct {
	Router       http.Handler // application router
	OpsRouter    http.Handler // probes and metrics
	MockNodeRepo *MockNodeRepository
	GrpcFactory  *GrpcClientFactoryMock
	Bus          sse.Bus // in-process bus of the app, delivering to the SSE clients of Router
	AccountRepo  *FakeAccountRepository
	SessionRepo  *FakeSessionRepository
	SetupRepo    *FakeSetupRepository
	Macaroons    *FakeMacaroonStore
	PeerLabels   *FakePeerLabelRepository
	TokenRepo    *FakeTokenRepo
	Mailer       *FakeMailer
	Clock        *FakeClock // used by every account service
	// Provisioner is the platform adding nodes; nil with WithFixedNodeProvisioner.
	Provisioner *FakeNodeProvisioner

	bootstrapNode string
	hasher        *crypto.BcryptHasher
	setup         *accountapp.SetupService

	mu          sync.Mutex
	adminCookie *http.Cookie
	logins      int
}

// HarnessOption changes the harness before the application is wired.
type HarnessOption func(*harnessSettings)

// harnessSettings is what an option can change: the configuration and the wiring.
type harnessSettings struct {
	cfg *config.Config
	// fixedNodes wires the real fixednodes adapter instead of the fake provisioner.
	fixedNodes bool
	// noMailer leaves the mailer out: mail is disabled.
	noMailer bool
}

// WithoutMailer disables mail, as an api started without SMTP_ADDR: the mailer given to the
// services is a nil interface.
func WithoutMailer() HarnessOption {
	return func(s *harnessSettings) { s.noMailer = true }
}

// WithConfig edits the configuration of the application.
func WithConfig(configure func(cfg *config.Config)) HarnessOption {
	return func(s *harnessSettings) { configure(s.cfg) }
}

// WithFixedNodeProvisioner wires the real fixednodes adapter (docker compose): no node can be
// added, and TestHarness.Provisioner is nil.
func WithFixedNodeProvisioner() HarnessOption {
	return func(s *harnessSettings) { s.fixedNodes = true }
}

// NewTestHarness initializes a harness whose setup is done: the admin exists.
func NewTestHarness(options ...HarnessOption) *TestHarness {
	h := NewTestHarnessFresh(options...)
	h.CompleteSetup()
	return h
}

// NewTestHarnessFresh initializes a harness before the first-run setup: there is no account.
func NewTestHarnessFresh(options ...HarnessOption) *TestHarness {
	// random test configuration
	cfg := &config.Config{
		ProjectPath:   "testdata",
		NodeStorage:   "testdata/nodes/",
		LndNetwork:    "simnet",
		LndDomain:     "lnd.test",
		Version:       "1.0.0",
		BootstrapNode: "lnd-0",
		CookieSecure:  "auto",
		MaxLndNodes:   8,
		AppBaseURL:    "http://app.test",
	}
	settings := &harnessSettings{cfg: cfg}
	for _, option := range options {
		option(settings)
	}

	// mock repositories
	mockNodeRepo := &MockNodeRepository{}
	accountRepo := NewFakeAccountRepository()
	sessionRepo := NewFakeSessionRepository()
	setupRepo := NewFakeSetupRepository(accountRepo)
	macaroons := NewFakeMacaroonStore(accountRepo)
	peerLabels := NewFakePeerLabelRepository()
	tokenRepo := NewFakeTokenRepo()
	mailer := NewFakeMailer()

	// mock factories
	grpcClientFactoryMock := NewGrpcClientFactoryMock()
	hasher := crypto.NewBcryptHasher(bcrypt.MinCost)
	clock := NewFakeClock()

	// wiring with mocks
	repos := &bootstrap.Repositories{
		Node:     mockNodeRepo,
		Account:  accountRepo,
		Session:  sessionRepo,
		Setup:    setupRepo,
		Macaroon: macaroons,

		PeerLabel: peerLabels,
		Token:     tokenRepo,
	}

	var provisioner *FakeNodeProvisioner
	var nodeProvisioner accountport.NodeProvisioner = fixednodes.NewNodeProvisioner()
	if !settings.fixedNodes {
		provisioner = NewFakeNodeProvisioner()
		nodeProvisioner = provisioner
	}

	factories := &bootstrap.Factories{
		GrpcClientFactory: grpcClientFactoryMock,
		PasswordHasher:    hasher,
		Clock:             clock,
		NodeProvisioner:   nodeProvisioner,
	}
	if !settings.noMailer {
		factories.Mailer = mailer // never assign a typed nil: the services test the interface
	}

	hub := sse.NewHub()
	bus := sse.NewLocalBus(hub)

	services := bootstrap.InitServices(repos, factories, bus, cfg)
	handlers := bootstrap.InitHandlers(services, hub, cfg)
	routers := bootstrap.InitRouters(handlers)

	return &TestHarness{
		Router:        routers.App,
		OpsRouter:     routers.Ops,
		MockNodeRepo:  mockNodeRepo,
		GrpcFactory:   grpcClientFactoryMock,
		Bus:           bus,
		AccountRepo:   accountRepo,
		SessionRepo:   sessionRepo,
		SetupRepo:     setupRepo,
		Macaroons:     macaroons,
		PeerLabels:    peerLabels,
		TokenRepo:     tokenRepo,
		Mailer:        mailer,
		Clock:         clock,
		Provisioner:   provisioner,
		bootstrapNode: cfg.BootstrapNode,
		hasher:        hasher,
		setup:         services.SetupService(),
	}
}

// CompleteSetup creates the admin, owner of the bootstrap node, without signing in.
func (h *TestHarness) CompleteSetup() {
	err := h.SetupRepo.CompleteSetup(context.Background(), h.newAccount(AdminUsername, AdminPassword, domain.RoleAdmin, h.bootstrapNode))
	if err != nil {
		panic(fmt.Sprintf("harness: complete the setup: %v", err))
	}
}

// CreateAccount inserts an account directly in the repository.
func (h *TestHarness) CreateAccount(username, password string, role domain.Role, nodeID string) domain.Account {
	account, err := h.AccountRepo.Create(context.Background(), h.newAccount(username, password, role, nodeID))
	if err != nil {
		panic(fmt.Sprintf("harness: create account %q: %v", username, err))
	}
	return account
}

func (h *TestHarness) newAccount(username, password string, role domain.Role, nodeID string) domain.Account {
	hash, err := h.hasher.Hash([]byte(password))
	if err != nil {
		panic(fmt.Sprintf("harness: hash a password: %v", err))
	}
	return domain.Account{Username: domain.Username(username), Role: role, NodeID: nodeID, PasswordHash: hash, CreatedAt: h.Clock.Now()}
}

// LoginAs creates a new account of the role and node and signs it in. It returns the session cookie.
func (h *TestHarness) LoginAs(role domain.Role, nodeID string) *http.Cookie {
	h.mu.Lock()
	h.logins++
	username := fmt.Sprintf("harness-%d", h.logins)
	h.mu.Unlock()

	h.CreateAccount(username, harnessPassword, role, nodeID)
	return h.login(username, harnessPassword)
}

// AdminCookie signs the admin in once and returns the same session cookie afterwards.
func (h *TestHarness) AdminCookie() *http.Cookie {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.adminCookie == nil {
		h.adminCookie = h.login(AdminUsername, AdminPassword)
	}
	return h.adminCookie
}

// IssueSetupCode issues a setup code as the api does at startup.
func (h *TestHarness) IssueSetupCode() string {
	code, err := h.setup.IssueCode(context.Background())
	if err != nil {
		panic(fmt.Sprintf("harness: issue a setup code: %v", err))
	}
	return code
}

// login goes through POST /login, like a browser.
func (h *TestHarness) login(username, password string) *http.Cookie {
	form := url.Values{"username": {username}, "password": {password}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.Router.ServeHTTP(rr, req)
	if rr.Code == http.StatusSeeOther {
		for _, cookie := range rr.Result().Cookies() {
			if cookie.Name == "lp_auth" {
				return cookie
			}
		}
	}
	panic(fmt.Sprintf("harness: login of %q failed with status %d", username, rr.Code))
}
