package config

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"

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
}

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

// Return the projectDir
func rootDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("Impossible de récupérer le chemin")
	}
	return filepath.Dir(file) + "/"
}
