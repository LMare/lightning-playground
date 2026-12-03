package bootstrap

import (
	"database/sql"
	"log"
	"time"

	config "github.com/Lmare/lightning-playground"
	accountapp "github.com/Lmare/lightning-playground/api/internal/business/account/application"
	accountport "github.com/Lmare/lightning-playground/api/internal/business/account/port"
	lightningapp "github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	lightningdomain "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	"github.com/Lmare/lightning-playground/api/internal/infra/crypto"
	"github.com/Lmare/lightning-playground/api/internal/infra/filesystem"
	"github.com/Lmare/lightning-playground/api/internal/infra/fixednodes"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	authhttp "github.com/Lmare/lightning-playground/api/internal/infra/http/auth"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
	lightninghttp "github.com/Lmare/lightning-playground/api/internal/infra/http/lightning"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/web"
	"github.com/Lmare/lightning-playground/api/internal/infra/kubernetes"
	natsbus "github.com/Lmare/lightning-playground/api/internal/infra/nats"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	smtpmail "github.com/Lmare/lightning-playground/api/internal/infra/smtp"
	sse "github.com/Lmare/lightning-playground/api/internal/infra/sse"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// passwordCost is the bcrypt cost of the stored passwords.
const passwordCost = 12

// Repositories groups outbound ports wired for the application.
type Repositories struct {
	Node    port.NodeRepository
	Account accountport.AccountRepository
	Session accountport.SessionRepository
	Setup   accountport.SetupRepository
	// Macaroon keeps the macaroons baked for the users.
	Macaroon lnd.MacaroonStore
	// PeerLabel keeps the names the admin gave to the peers.
	PeerLabel port.PeerLabelRepository
	// Token keeps the one-time tokens of the invitations and the password resets.
	Token accountport.TokenRepository
}

// Factories groups technical factories and tools (e.g. LND gRPC).
type Factories struct {
	GrpcClientFactory lnd.GrpcClientFactory
	PasswordHasher    accountport.PasswordHasher
	Clock             accountport.Clock
	// NodeProvisioner adds nodes to the platform.
	NodeProvisioner accountport.NodeProvisioner
	// Mailer sends the mails; nil when mail is disabled.
	Mailer accountport.Mailer
}

type services struct {
	auth       *accountapp.AuthService
	setup      *accountapp.SetupService
	account    *accountapp.AccountService
	resets     *accountapp.PasswordResetService
	node       *lightningapp.NodeService
	channel    *lightningapp.ChannelService
	graph      *lightningapp.GraphService
	nodeAccess *lightningapp.NodeAccessService
}

// SetupService returns the first-run setup use cases.
func (s *services) SetupService() *accountapp.SetupService { return s.setup }

type handlers struct {
	auth        *authhttp.Handler
	lightning   *lightninghttp.Handler
	probe       *common.ProbeHandler
	version     *common.VersionHandler
	streamEvent *common.StreamHandler
	web         *web.Handler
}

// App is the initialized application: what the api binary runs.
type App struct {
	DB      *sql.DB
	Routers Routers
	Setup   *accountapp.SetupService
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// ------------------- Initialization functions -------------------

// InitDB opens the Postgres connection.
func InitDB(cfg *config.Config) (*sql.DB, error) {
	return postgres.NewPostgresDB(cfg.DSN)
}

// InitRepositories builds persistence adapters.
func InitRepositories(db *sql.DB, conf *config.Config) *Repositories {
	return &Repositories{
		Node:     filesystem.NewNodeRepositoryFileSystem(conf),
		Account:  postgres.NewPostgresAccountRepository(db),
		Session:  postgres.NewPostgresSessionRepository(db),
		Setup:    postgres.NewPostgresSetupRepository(db),
		Macaroon: postgres.NewPostgresMacaroonStore(db),

		PeerLabel: postgres.NewPostgresPeerLabelRepository(db),
		Token:     postgres.NewPostgresTokenRepository(db),
	}
}

// InitFactories builds shared factories. NODE_PROVISIONER picks how nodes are added; an unknown
// value, or a Kubernetes client that cannot be built, stops the api.
func InitFactories(cfg *config.Config) (*Factories, error) {
	// the mails (invite, reset links) go to a fake mailbox: never outside simnet
	if cfg.SMTPAddr != "" && cfg.LndNetwork != "simnet" {
		return nil, exception.NewError("SMTP_ADDR is set but LND_NETWORK is "+cfg.LndNetwork+": mail is only allowed on simnet", nil)
	}
	provisioner, err := initNodeProvisioner(cfg)
	if err != nil {
		return nil, err
	}
	factories := &Factories{
		GrpcClientFactory: lnd.NewGrpcClientFactory(),
		PasswordHasher:    crypto.NewBcryptHasher(passwordCost),
		Clock:             systemClock{},
		NodeProvisioner:   provisioner,
	}
	// the interface stays nil without a server: a nil *Mailer inside it would count as a mailer
	if cfg.SMTPAddr != "" {
		factories.Mailer = smtpmail.NewMailer(cfg.SMTPAddr, cfg.SMTPFrom)
	}
	return factories, nil
}

func initNodeProvisioner(cfg *config.Config) (accountport.NodeProvisioner, error) {
	switch cfg.NodeProvisioner {
	case "":
		return fixednodes.NewNodeProvisioner(), nil
	case "kubernetes":
		return kubernetes.NewInClusterNodeProvisioner(cfg.KubeNamespace, cfg.LndStatefulSet)
	default:
		return nil, exception.NewError("Unknown NODE_PROVISIONER "+cfg.NodeProvisioner+" (expected kubernetes or empty)", nil)
	}
}

// InitBus picks the notification bus delivering to hub: NATS when NATS_URL is set, shared by all
// the api instances, else the in-process one. It returns the readiness checks of the bus.
func InitBus(cfg *config.Config, hub *sse.Hub) (sse.Bus, []common.ReadinessCheck, error) {
	if cfg.NATSURL == "" {
		return sse.NewLocalBus(hub), nil, nil
	}
	bus, err := natsbus.Connect(cfg.NATSURL, hub)
	if err != nil {
		return nil, nil, err
	}
	return bus, []common.ReadinessCheck{bus.Ready}, nil
}

// InitServices wires the application layer and LND services; notifications go out on bus.
func InitServices(r *Repositories, f *Factories, bus sse.Bus, conf *config.Config) *services {
	lnd := lnd.NewGateway(f.GrpcClientFactory, lnd.NewConfigConnectionResolver(conf), lnd.WithMacaroonStore(r.Macaroon))
	node := lightningapp.NewNodeService(r.Node, lnd, lnd, sse.NewNodeNotifier(bus),
		lightningapp.WithBootstrapWallet(bootstrapWallet(conf)))
	accountOptions := []accountapp.AccountOption{accountapp.WithNodeProvisioner(f.NodeProvisioner, conf.MaxLndNodes)}
	if f.Mailer != nil {
		accountOptions = append(accountOptions, accountapp.WithMailer(f.Mailer, r.Token, conf.AppBaseURL))
	}
	resets := accountapp.NewPasswordResetService(r.Account, r.Token, r.Session, f.PasswordHasher, f.Clock)
	if f.Mailer != nil {
		resets.WithMailer(f.Mailer, conf.AppBaseURL)
	}
	return &services{
		auth:       accountapp.NewAuthService(r.Account, r.Session, f.PasswordHasher, f.Clock),
		setup:      accountapp.NewSetupService(r.Account, r.Setup, r.Session, f.PasswordHasher, f.Clock),
		account:    accountapp.NewAccountService(r.Account, f.PasswordHasher, f.Clock, r.Node, accountOptions...),
		resets:     resets,
		node:       node,
		channel:    lightningapp.NewChannelService(lnd, lnd, sse.NewPaymentNotifier(bus), lightningapp.WithPeerLabels(r.PeerLabel)),
		graph:      lightningapp.NewGraphService(r.Node, lnd, lnd, lnd, r.PeerLabel),
		nodeAccess: lightningapp.NewNodeAccessService(lnd),
	}
}

// bootstrapWallet reads the bootstrap node and its seed from the configuration. A wrong value
// does not stop the application: it is logged (never the seed), and the setup page of the node
// tells about it.
func bootstrapWallet(conf *config.Config) lightningdomain.BootstrapWallet {
	node, err := lightningdomain.ParseNodeID(conf.BootstrapNode)
	if err != nil {
		log.Printf("[ERROR] BOOTSTRAP_NODE %q is not a valid node id", conf.BootstrapNode)
	}
	wallet, err := lightningdomain.NewBootstrapWallet(node, conf.BootstrapWalletSeed)
	if err != nil {
		log.Printf("[ERROR] BOOTSTRAP_WALLET_SEED is not a seed of 24 words: the wallet of the node %q cannot be restored", node)
	}
	return wallet
}

// InitHandlers builds HTTP adapters; hub holds the SSE clients of the stream route.
func InitHandlers(s *services, hub *sse.Hub, conf *config.Config, readinessChecks ...common.ReadinessCheck) *handlers {
	pages := web.NewHandler(s.node)
	return &handlers{
		auth: authhttp.NewHandler(s.auth, s.setup, s.account, s.resets, s.nodeAccess, s.node, pages, authhttp.Config{
			CookieSecure:         conf.CookieSecure,
			BootstrapNode:        conf.BootstrapNode,
			SessionCheckInterval: conf.StreamSessionCheckInterval,
		}),
		lightning:   lightninghttp.NewHandler(s.node, s.channel, s.graph),
		probe:       common.NewProbeHandler(readinessChecks...),
		version:     common.NewVersionHandler(conf.Version),
		streamEvent: common.NewStreamHandler(hub),
		web:         pages,
	}
}

// InitApp is the root composition entrypoint for the api binary.
func InitApp(cfg *config.Config) (*App, error) {
	db, err := InitDB(cfg)
	if err != nil {
		return nil, exception.NewError("Failed to initialize database", err)
	}
	repos := InitRepositories(db, cfg)
	factories, err := InitFactories(cfg)
	if err != nil {
		return nil, exception.NewError("Failed to initialize the node provisioner", err)
	}
	hub := sse.NewHub()
	bus, readinessChecks, err := InitBus(cfg, hub)
	if err != nil {
		return nil, exception.NewError("Failed to initialize the notification bus", err)
	}
	services := InitServices(repos, factories, bus, cfg)
	handlers := InitHandlers(services, hub, cfg, readinessChecks...)
	return &App{DB: db, Routers: InitRouters(handlers), Setup: services.SetupService()}, nil
}
