package miner_test

import (
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGetenv mimics os.LookupEnv's signature backed by a map, so LoadConfig can be tested without
// touching the process environment.
func fakeGetenv(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

// case 9: with no env set, the defaults apply.
func TestLoadConfig_Defaults(t *testing.T) {
	cfg, err := miner.LoadConfig(fakeGetenv(nil))
	require.NoError(t, err)

	assert.Equal(t, 10*time.Minute, cfg.Interval)
	assert.Equal(t, "https://localhost:18556", cfg.RPCURL)
	assert.Equal(t, "user", cfg.RPCUser)
	assert.Equal(t, "pass", cfg.RPCPass)
	assert.Equal(t, "/root/.btcd/rpc.cert", cfg.RPCCert)
	assert.Equal(t, "", cfg.NATSURL)
}

// case 9: MINER_INTERVAL=0 disables mining, and LoadConfig does not treat it as an error.
func TestLoadConfig_ZeroIntervalDisablesMining(t *testing.T) {
	cfg, err := miner.LoadConfig(fakeGetenv(map[string]string{"MINER_INTERVAL": "0"}))
	require.NoError(t, err)
	assert.Equal(t, time.Duration(0), cfg.Interval)
}

// case 9: a negative or unparsable MINER_INTERVAL is an error.
func TestLoadConfig_InvalidInterval(t *testing.T) {
	for _, v := range []string{"-5m", "-1s", "not-a-duration"} {
		t.Run(v, func(t *testing.T) {
			_, err := miner.LoadConfig(fakeGetenv(map[string]string{"MINER_INTERVAL": v}))
			assert.Error(t, err)
		})
	}
}

// LoadConfig must read every variable of its table, not only MINER_INTERVAL, since the sidecar is
// configured differently on k8s and on compose.
func TestLoadConfig_EveryVariableOverridesItsDefault(t *testing.T) {
	cfg, err := miner.LoadConfig(fakeGetenv(map[string]string{
		"MINER_INTERVAL": "5s",
		"BTCD_RPC_URL":   "https://btcd:18556",
		"BTCD_RPC_USER":  "alice",
		"BTCD_RPC_PASS":  "topsecret",
		"BTCD_RPC_CERT":  "/custom/rpc.cert",
		"NATS_URL":       "nats://nats:4222",
	}))
	require.NoError(t, err)

	assert.Equal(t, 5*time.Second, cfg.Interval)
	assert.Equal(t, "https://btcd:18556", cfg.RPCURL)
	assert.Equal(t, "alice", cfg.RPCUser)
	assert.Equal(t, "topsecret", cfg.RPCPass)
	assert.Equal(t, "/custom/rpc.cert", cfg.RPCCert)
	assert.Equal(t, "nats://nats:4222", cfg.NATSURL)
}
