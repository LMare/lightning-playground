package config

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	APIPort         string
	APIOpsPort      string
	ProjectPath     string
	NodeStorage     string
	NodeNamePattern string
	LndNetwork      string
	LndDomain       string
	Version         string
	DSN             string
	NATSURL         string // empty: no NATS, notifications stay in the process
	CookieSecure    string // Secure flag of the session cookie: "auto" (follows the request), "true" or "false"
	BootstrapNode   string // node given to the admin by the first-run setup
	// BootstrapWalletSeed is the 24-word seed the wallet of the bootstrap node is restored from,
	// words separated by whitespace; the mining address belongs to it. Empty: no seed. Simnet only.
	BootstrapWalletSeed string
	// StreamSessionCheckInterval is how often an open event stream checks its session again.
	StreamSessionCheckInterval time.Duration
	// NodeProvisioner picks how nodes are added: "" (fixed nodes, docker compose) or "kubernetes".
	NodeProvisioner string
	// MaxLndNodes is the most nodes the platform may run, the admin's own included.
	MaxLndNodes int
	// KubeNamespace and LndStatefulSet locate the StatefulSet scaled to add a node.
	KubeNamespace  string
	LndStatefulSet string
	// SMTPAddr is the host:port of the SMTP server receiving the mails; empty: mail is disabled.
	SMTPAddr string
	// SMTPFrom is the sender of the mails.
	SMTPFrom string
	// AppBaseURL is the public URL of the app, the base of the links sent by mail.
	AppBaseURL string
}

// defaultStreamSessionCheckInterval applies when SSE_SESSION_CHECK_INTERVAL is unset or invalid.
const defaultStreamSessionCheckInterval = 10 * time.Second

// defaultMaxLndNodes applies when MAX_LND_NODES is unset or invalid.
const defaultMaxLndNodes = 8

var (
	cfg  *Config
	once sync.Once
)

func Load() *Config {
	once.Do(func() {
		err := godotenv.Load()
		if err != nil {
			log.Println("Aucun fichier .env trouvé")
		}

		cfg = &Config{
			APIPort:         getEnv("API_PORT", "8080"),
			APIOpsPort:      getEnv("API_OPS_PORT", "9090"),
			ProjectPath:     rootDir(),
			NodeStorage:     getEnv("NODE_STORAGE", "/app/node-storage/"),
			NodeNamePattern: getEnv("NODE_NAME_PATTERN", "lnd-*"),
			LndNetwork:      getEnv("LND_NETWORK", "simnet"),
			LndDomain:       getEnv("LND_DOMAIN", "lnd-headless.lightning-playground.svc.cluster.local"),
			Version:         getEnv("APP_VERSION", "0.1.0"),
			DSN:             getEnv("POSTGRES_DSN", "postgres://user:password@localhost:5432/mydb?sslmode=disable"),
			NATSURL:         getEnv("NATS_URL", ""),
			CookieSecure:    getEnv("COOKIE_SECURE", "auto"),
			BootstrapNode:   getEnv("BOOTSTRAP_NODE", "lnd-0"),

			BootstrapWalletSeed:        getEnv("BOOTSTRAP_WALLET_SEED", ""),
			StreamSessionCheckInterval: getDurationEnv("SSE_SESSION_CHECK_INTERVAL", defaultStreamSessionCheckInterval),
			NodeProvisioner:            getEnv("NODE_PROVISIONER", ""),
			MaxLndNodes:                getPositiveIntEnv("MAX_LND_NODES", defaultMaxLndNodes),
			KubeNamespace:              getEnv("POD_NAMESPACE", "lightning-playground"),
			LndStatefulSet:             getEnv("LND_STATEFULSET", "lnd"),
			SMTPAddr:                   getEnv("SMTP_ADDR", ""),
			SMTPFrom:                   getEnv("SMTP_FROM", "noreply@lightning-playground.local"),
			AppBaseURL:                 getEnv("APP_BASE_URL", "http://localhost:8080"),
		}
	})

	return cfg
}

func getEnv(key, defaultVal string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultVal
}

// getDurationEnv reads a positive duration ("10s"); anything else gives the default.
func getDurationEnv(key string, defaultVal time.Duration) time.Duration {
	raw := getEnv(key, "")
	if raw == "" {
		return defaultVal
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		log.Printf("invalid %s %q, using %s", key, raw, defaultVal)
		return defaultVal
	}
	return value
}

// getPositiveIntEnv reads an integer of at least 1; anything else gives the default.
func getPositiveIntEnv(key string, defaultVal int) int {
	raw := getEnv(key, "")
	if raw == "" {
		return defaultVal
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		log.Printf("invalid %s %q, using %d", key, raw, defaultVal)
		return defaultVal
	}
	return value
}

// Return the projectDir
func rootDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("Impossible de récupérer le chemin")
	}
	return filepath.Dir(file) + "/"
}
