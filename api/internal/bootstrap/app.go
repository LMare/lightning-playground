package bootstrap

import (
	"database/sql"

	config "github.com/Lmare/lightning-playground"
	lightningapp "github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	userapp "github.com/Lmare/lightning-playground/api/internal/business/user/application"
	userport "github.com/Lmare/lightning-playground/api/internal/business/user/port"
	"github.com/Lmare/lightning-playground/api/internal/infra/filesystem"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
	lightninghttp "github.com/Lmare/lightning-playground/api/internal/infra/http/lightning"
	userhttp "github.com/Lmare/lightning-playground/api/internal/infra/http/user"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/web"
	natsbus "github.com/Lmare/lightning-playground/api/internal/infra/nats"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	userpostgres "github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	sse "github.com/Lmare/lightning-playground/api/internal/infra/sse"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// Repositories groups outbound ports wired for the application.
type Repositories struct {
	User userport.UserRepository
	Node port.NodeRepository
}

// Factories groups technical factories (e.g. LND gRPC).
type Factories struct {
	GrpcClientFactory lnd.GrpcClientFactory
}

type services struct {
	user    *userapp.UserService
	node    *lightningapp.NodeService
	channel *lightningapp.ChannelService
}

type handlers struct {
	user        *userhttp.Handler
	lightning   *lightninghttp.Handler
	probe       *common.ProbeHandler
	version     *common.VersionHandler
	streamEvent *common.StreamHandler
	web         *web.Handler
}

// ------------------- Initialization functions -------------------

// InitDB opens the Postgres connection.
func InitDB(cfg *config.Config) (*sql.DB, error) {
	return postgres.NewPostgresDB(cfg.DSN)
}

// InitRepositories builds persistence adapters.
func InitRepositories(db *sql.DB, conf *config.Config) *Repositories {
	return &Repositories{
		User: userpostgres.NewPostgresUserRepository(db),
		Node: filesystem.NewNodeRepositoryFileSystem(conf),
	}
}

// InitFactories builds shared factories.
func InitFactories() *Factories {
	return &Factories{
		GrpcClientFactory: lnd.NewGrpcClientFactory(),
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
	lnd := lnd.NewGateway(f.GrpcClientFactory, lnd.NewConfigConnectionResolver(conf))
	return &services{
		user:    userapp.NewUserService(r.User),
		node:    lightningapp.NewNodeService(r.Node, lnd, lnd, sse.NewNodeNotifier(bus)),
		channel: lightningapp.NewChannelService(lnd, lnd, sse.NewPaymentNotifier(bus)),
	}
}

// InitHandlers builds HTTP adapters; hub holds the SSE clients of the stream route.
func InitHandlers(s *services, hub *sse.Hub, conf *config.Config, readinessChecks ...common.ReadinessCheck) *handlers {
	return &handlers{
		user:        userhttp.NewHandler(s.user),
		lightning:   lightninghttp.NewHandler(s.node, s.channel),
		probe:       common.NewProbeHandler(readinessChecks...),
		version:     common.NewVersionHandler(conf.Version),
		streamEvent: common.NewStreamHandler(hub),
		web:         web.NewHandler(s.node),
	}
}

// InitApp is the root composition entrypoint for the api binary.
func InitApp(cfg *config.Config) (*sql.DB, Routers, error) {
	db, err := InitDB(cfg)
	if err != nil {
		return nil, Routers{}, exception.NewError("Failed to initialize database", err)
	}
	repos := InitRepositories(db, cfg)
	factories := InitFactories()
	hub := sse.NewHub()
	bus, readinessChecks, err := InitBus(cfg, hub)
	if err != nil {
		return nil, Routers{}, exception.NewError("Failed to initialize the notification bus", err)
	}
	services := InitServices(repos, factories, bus, cfg)
	handlers := InitHandlers(services, hub, cfg, readinessChecks...)
	return db, InitRouters(handlers), nil
}
