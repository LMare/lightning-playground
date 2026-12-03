// Package miner mines a block on the simnet btcd node every MINER_INTERVAL and announces it on
// NATS, so that the simnet chain keeps moving without anyone running `btcctl generate` by hand. At
// start it also brings a young chain up to MINER_BOOTSTRAP_HEIGHT.
package miner

import (
	"fmt"
	"strconv"
	"time"
)

// Config holds everything the miner needs: how often to mine, how to reach btcd's JSON-RPC, and
// where to announce mined blocks.
type Config struct {
	// Interval between two mined blocks. 0 disables mining.
	Interval time.Duration
	// BootstrapHeight is the chain height mined up to at start. 0 disables the bootstrap.
	BootstrapHeight int64
	RPCURL          string
	RPCUser         string
	RPCPass         string
	RPCCert         string
	// NATSURL is empty when no announcement should be made (NoopAnnouncer).
	NATSURL string
}

const (
	defaultInterval = 10 * time.Minute
	defaultRPCURL   = "https://localhost:18556"
	defaultRPCUser  = "user"
	defaultRPCPass  = "pass"
	defaultRPCCert  = "/root/.btcd/rpc.cert"
)

// LoadConfig reads the miner's configuration from the environment (via getenv, so tests do not
// need to touch the process environment). It follows the same getEnv pattern as the sidecars and
// the root config, without depending on either (the sidecars do not load a .env file).
func LoadConfig(getenv func(string) (string, bool)) (Config, error) {
	intervalStr, ok := getenv("MINER_INTERVAL")
	if !ok || intervalStr == "" {
		intervalStr = "10m"
	}
	interval, err := time.ParseDuration(intervalStr)
	if err != nil {
		return Config{}, fmt.Errorf("invalid MINER_INTERVAL %q: %w", intervalStr, err)
	}
	if interval < 0 {
		return Config{}, fmt.Errorf("MINER_INTERVAL must not be negative, got %q", intervalStr)
	}

	var bootstrapHeight int64
	if heightStr, ok := getenv("MINER_BOOTSTRAP_HEIGHT"); ok && heightStr != "" {
		bootstrapHeight, err = strconv.ParseInt(heightStr, 10, 64)
		if err != nil || bootstrapHeight < 0 {
			return Config{}, fmt.Errorf("MINER_BOOTSTRAP_HEIGHT must be a number of blocks (0 disables it), got %q", heightStr)
		}
	}

	return Config{
		Interval:        interval,
		BootstrapHeight: bootstrapHeight,
		RPCURL:          getenvDefault(getenv, "BTCD_RPC_URL", defaultRPCURL),
		RPCUser:         getenvDefault(getenv, "BTCD_RPC_USER", defaultRPCUser),
		RPCPass:         getenvDefault(getenv, "BTCD_RPC_PASS", defaultRPCPass),
		RPCCert:         getenvDefault(getenv, "BTCD_RPC_CERT", defaultRPCCert),
		NATSURL:         getenvDefault(getenv, "NATS_URL", ""),
	}, nil
}

func getenvDefault(getenv func(string) (string, bool), key, def string) string {
	if v, ok := getenv(key); ok {
		return v
	}
	return def
}
