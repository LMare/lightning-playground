package bootstrap

import (
	"fmt"
	"net/http"
	"strings"

	authhttp "github.com/Lmare/lightning-playground/api/internal/infra/http/auth"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/web"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type route struct {
	path     string
	handlers map[string]func(http.ResponseWriter, *http.Request)
	// public routes need no session; every other one does (default deny)
	public bool
}

type router struct {
	routes     map[string]*route
	prefixes   map[string]*route
	metrics    *prometheus.CounterVec
	registry   *prometheus.Registry
	instrument bool
}

// metrics is shared by the app and ops routers: one registry, one counter.
type metrics struct {
	counter  *prometheus.CounterVec
	registry *prometheus.Registry
}

func newMetrics() *metrics {
	reg := prometheus.NewRegistry()
	requestCounter := prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total number of HTTP requests",
		},
		[]string{"handler", "method"},
	)
	reg.MustRegister(requestCounter)
	return &metrics{counter: requestCounter, registry: reg}
}

// newRouter builds a router; only an instrumented router counts its requests.
func newRouter(m *metrics, instrument bool) *router {
	return &router{
		routes:     make(map[string]*route),
		prefixes:   make(map[string]*route),
		metrics:    m.counter,
		registry:   m.registry,
		instrument: instrument,
	}
}

// Routers groups the two listeners of the API: the application (pages, fragments, JSON,
// SSE, assets) and the ops one (probes and metrics, cluster-internal).
type Routers struct {
	App http.Handler
	Ops http.Handler
}

func InitRouters(handlers *handlers) Routers {
	m := newMetrics()
	app := initAppRouter(handlers, m)
	// every app route gets a browser session id, refuses cross-site writes, needs a signed-in
	// account unless it is public, and drives the nodes on behalf of that account; the ops ones do
	// none of this
	protected := common.WithSession(authhttp.CSRF(handlers.auth.RequireAuth(app.isPublic, withActor(app))))
	return Routers{App: protected, Ops: initOpsRouter(handlers, m)}
}

func initOpsRouter(handlers *handlers, m *metrics) http.Handler {
	router := newRouter(m, false)
	router.add("/health", http.MethodGet, handlers.probe.HandleHealth)
	router.add("/ready", http.MethodGet, handlers.probe.HandleReady)
	router.add("/metrics", http.MethodGet, router.handleMetrics)
	return router
}

func initAppRouter(handlers *handlers, m *metrics) *router {
	router := newRouter(m, true)
	admin := authhttp.AdminOnly

	router.add("/", http.MethodGet, handlers.web.HandleHome)
	router.add("/hello", http.MethodGet, handlers.web.HandleHome)
	router.add("/node", http.MethodGet, handlers.web.HandleNodePage)
	router.add("/node/panel", http.MethodGet, handlers.web.HandleNodePanel)
	router.add("/graph", http.MethodGet, handlers.web.HandleGraphPage)
	router.add("/account", http.MethodGet, handlers.web.HandleAccountPage)
	router.add("/admin/users", http.MethodGet, admin(handlers.web.HandleAdminUsersPage))
	router.add("/setup/node", http.MethodGet, admin(handlers.web.HandleSetupNodePage))

	router.addPublic("/login", http.MethodGet, handlers.auth.HandleLoginPage)
	router.addPublic("/login", http.MethodPost, handlers.auth.HandleLogin)
	router.addPublic("/setup", http.MethodGet, handlers.auth.HandleSetupPage)
	router.addPublic("/setup", http.MethodPost, handlers.auth.HandleSetup)
	router.addPublic("/forgot", http.MethodGet, handlers.auth.HandleForgotPage)
	router.addPublic("/forgot", http.MethodPost, handlers.auth.HandleForgot)
	router.addPublic("/set-password", http.MethodGet, handlers.auth.HandleSetPasswordPage)
	router.addPublic("/set-password", http.MethodPost, handlers.auth.HandleSetPassword)
	router.addPublicPrefix("/asset/", http.MethodGet, web.StaticHandler().ServeHTTP)

	router.addAPI("/auth/logout", http.MethodPost, handlers.auth.HandleLogout)
	router.addAPI("/auth/password", http.MethodPost, handlers.auth.HandleChangePassword)
	router.addAPI("/auth/email", http.MethodPost, handlers.auth.HandleChangeEmail)
	router.addAPI("/accounts", http.MethodGet, admin(handlers.auth.HandleListAccounts))
	router.addAPI("/accounts", http.MethodPost, admin(handlers.auth.HandleCreateAccount))
	router.addAPI("/accounts/invitation", http.MethodPost, admin(handlers.auth.HandleResendInvitation))
	router.addAPI("/accounts/node", http.MethodPut, admin(handlers.auth.HandleAssignNode))
	router.addAPI("/accounts/nodes", http.MethodGet, admin(handlers.auth.HandleNodePool))
	router.addAPI("/accounts/nodes", http.MethodPost, admin(handlers.auth.HandleAddNode))

	router.addAPI("/setup/node/wallet", http.MethodPost, admin(handlers.lightning.HandleRestoreBootstrapWallet))

	router.addAPI("/lightning/alias", http.MethodPut, handlers.lightning.HandleUpdateNodeAlias)
	router.addAPI("/lightning/channel", http.MethodPost, handlers.lightning.HandleOpenChannel)
	router.addAPI("/lightning/channel/close", http.MethodPost, handlers.lightning.HandleCloseChannel)
	router.addAPI("/lightning/balance", http.MethodGet, handlers.lightning.HandleGetBalance)
	router.addAPI("/lightning/channels", http.MethodGet, handlers.lightning.HandleListChannels)
	router.addAPI("/lightning/graph", http.MethodGet, handlers.lightning.HandleChannelGraph)
	router.addAPI("/lightning/invoice", http.MethodPost, handlers.lightning.HandleCreateInvoice)
	router.addAPI("/lightning/nodes", http.MethodGet, handlers.lightning.HandleListOfNodes)
	router.addAPI("/lightning/nodeInfo", http.MethodGet, handlers.lightning.HandleNodeInfo)
	router.addAPI("/lightning/payment", http.MethodPost, handlers.lightning.HandleMakePayment)
	router.addAPI("/lightning/peer", http.MethodPost, handlers.lightning.HandleAddPeer)
	router.addAPI("/lightning/peer-labels", http.MethodGet, handlers.lightning.HandleListPeerLabels)
	router.addAPI("/lightning/peer-labels", http.MethodPut, admin(handlers.lightning.HandleSetPeerLabel))
	router.addAPI("/lightning/peer-labels", http.MethodDelete, admin(handlers.lightning.HandleRemovePeerLabel))
	router.addAPI("/lightning/wallet/create", http.MethodPost, handlers.lightning.HandleCreateWallet)
	router.addAPI("/lightning/wallet/unlock", http.MethodPost, handlers.lightning.HandleUnlockWallet)
	router.addAPI("/lightning/uri", http.MethodGet, handlers.lightning.HandleShowUri)

	// the stream stays open: it ends with its session
	router.addAPI("/stream-event", http.MethodGet, handlers.auth.EndWithSession(handlers.streamEvent.HandleStreamEvent))
	router.addAPI("/version", http.MethodGet, handlers.version.HandleVersion)

	return router
}

// apiPrefix is the versioned prefix of every non-page route (fragments, JSON, SSE).
const apiPrefix = "/api/v1"

// addAPI registers a route under apiPrefix; the metrics label is the prefixed path.
func (router *router) addAPI(path string, verbe string, callback func(http.ResponseWriter, *http.Request)) {
	router.add(apiPrefix+path, verbe, callback)
}

func (router *router) add(path string, verbe string, callback func(http.ResponseWriter, *http.Request)) {
	if _, exist := router.routes[path]; !exist {
		router.routes[path] = &route{path: path, handlers: make(map[string]func(http.ResponseWriter, *http.Request))}
	}
	if router.instrument {
		router.routes[path].handlers[verbe] = router.wrapHandlerWithMetrics(path, callback)
	} else {
		router.routes[path].handlers[verbe] = callback
	}
}

// addPublic registers a route reachable without a session.
func (router *router) addPublic(path string, verbe string, callback func(http.ResponseWriter, *http.Request)) {
	router.add(path, verbe, callback)
	router.routes[path].public = true
}

// addPublicPrefix registers a prefix reachable without a session.
func (router *router) addPublicPrefix(prefix string, verbe string, callback func(http.ResponseWriter, *http.Request)) {
	router.addPrefix(prefix, verbe, callback)
	router.prefixes[prefix].public = true
}

// match finds the route serving the path: the exact one, else the one of its longest prefix. It is
// the only lookup: what decides whether a request is public is what serves it.
func (router *router) match(path string) (*route, bool) {
	if r, ok := router.routes[path]; ok {
		return r, true
	}
	var longest *route
	for prefix, r := range router.prefixes {
		if strings.HasPrefix(path, prefix) && (longest == nil || len(prefix) > len(longest.path)) {
			longest = r
		}
	}
	return longest, longest != nil
}

// isPublic tells whether the request is served by a public route. An unknown path is not.
func (router *router) isPublic(req *http.Request) bool {
	r, ok := router.match(req.URL.Path)
	return ok && r.public
}

// addPrefix registers a handler for every path under prefix; the metrics label is the prefix.
func (router *router) addPrefix(prefix string, verbe string, callback func(http.ResponseWriter, *http.Request)) {
	if _, exist := router.prefixes[prefix]; !exist {
		router.prefixes[prefix] = &route{path: prefix, handlers: make(map[string]func(http.ResponseWriter, *http.Request))}
	}
	if router.instrument {
		router.prefixes[prefix].handlers[verbe] = router.wrapHandlerWithMetrics(prefix, callback)
	} else {
		router.prefixes[prefix].handlers[verbe] = callback
	}
}

// wrapHandlerWithMetrics adds Prometheus instrumentation around the handler
func (router *router) wrapHandlerWithMetrics(handlerName string, h func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		router.metrics.WithLabelValues(handlerName, r.Method).Inc()
		h(w, r)
	}
}

func (router *router) count(handler, method string) {
	if router.instrument {
		router.metrics.WithLabelValues(handler, method).Inc()
	}
}

// handleMetrics exposes Prometheus metrics
func (router *router) handleMetrics(w http.ResponseWriter, r *http.Request) {
	promhttp.HandlerFor(router.registry, promhttp.HandlerOpts{}).ServeHTTP(w, r)
}

func (router *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r, ok := router.match(req.URL.Path)
	if !ok {
		http.NotFound(w, req)
		return
	}
	handler, ok := r.handlers[req.Method]
	if !ok {
		router.count(r.path, req.Method)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// the files served under a prefix are not logged
	if _, exact := router.routes[req.URL.Path]; exact {
		fmt.Println("ServeHTTP:", req.Method, req.URL.Path)
	}
	handler(w, req)
}
