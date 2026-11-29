package miner_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	rpcUser = "user"
	rpcPass = "s3cret-pass"
)

// writeCertFile writes the PEM-encoded certificate of a TLS test server to a temp file, since the
// miner reads its trusted CA from a file (BTCD_RPC_CERT), not from the live connection.
func writeCertFile(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	require.NotEmpty(t, srv.Certificate().Raw)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	path := filepath.Join(t.TempDir(), "rpc.cert")
	require.NoError(t, os.WriteFile(path, pemBytes, 0o600))
	return path
}

// unrelatedCertFile writes a self-signed certificate that has nothing to do with any test server,
// to check that the RPC client rejects a server whose certificate is not the configured one.
func unrelatedCertFile(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "unrelated-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	path := filepath.Join(t.TempDir(), "unrelated.cert")
	require.NoError(t, os.WriteFile(path, pemBytes, 0o600))
	return path
}

// rpcCall is one JSON-RPC call observed by the mock btcd server.
type rpcCall struct {
	Method string
	Params []json.RawMessage
}

// jsonRPCRequest mirrors the JSON-RPC 1.0 request body the miner is expected to send.
type jsonRPCRequest struct {
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
	ID     json.RawMessage   `json:"id"`
}

func writeRPCResponse(w http.ResponseWriter, id json.RawMessage, result any, rpcErr any) {
	if len(id) == 0 {
		id = json.RawMessage("1")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"result": result, "error": rpcErr, "id": id})
}

// newBtcdMock simulates enough of btcd's JSON-RPC endpoint to drive RPCClient: basic auth, then
// "generate" and "getblockheader". When handle is nil, it answers the happy path for both methods.
// The handler runs on its own goroutine (net/http), so it never calls any *testing.T method that
// could fail the test from there; every call is simply recorded for the test goroutine to assert on.
func newBtcdMock(calls *[]rpcCall, mu *sync.Mutex, handle func(w http.ResponseWriter, call rpcCall)) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != rpcUser || pass != rpcPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req jsonRPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := rpcCall{Method: req.Method, Params: req.Params}
		mu.Lock()
		*calls = append(*calls, call)
		mu.Unlock()

		if handle != nil {
			handle(w, call)
			return
		}
		switch req.Method {
		case "generate":
			writeRPCResponse(w, req.ID, []string{"00000000deadbeef"}, nil)
		case "getblockheader":
			writeRPCResponse(w, req.ID, map[string]any{"hash": "00000000deadbeef", "height": 123}, nil)
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
}

func cfgFor(srv *httptest.Server, certPath string) miner.Config {
	return miner.Config{RPCURL: srv.URL, RPCUser: rpcUser, RPCPass: rpcPass, RPCCert: certPath}
}

func paramsJSON(t *testing.T, params []json.RawMessage) string {
	t.Helper()
	b, err := json.Marshal(params)
	require.NoError(t, err)
	return string(b)
}

// case 6: Generate sends "generate" [1], then "getblockheader" [hash, true], both with basic
// auth, and returns that exact height and hash (reading the header of the hash it just mined,
// rather than the chain tip, avoids a race with someone mining by hand).
func TestRPCClient_Generate(t *testing.T) {
	var mu sync.Mutex
	var calls []rpcCall
	srv := newBtcdMock(&calls, &mu, nil)
	defer srv.Close()
	cert := writeCertFile(t, srv)

	client, err := miner.NewRPCClient(cfgFor(srv, cert))
	require.NoError(t, err)

	block, err := client.Generate(context.Background())
	require.NoError(t, err)
	assert.Equal(t, miner.Block{Height: 123, Hash: "00000000deadbeef"}, block)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, calls, 2)
	assert.Equal(t, "generate", calls[0].Method)
	assert.JSONEq(t, "[1]", paramsJSON(t, calls[0].Params))
	assert.Equal(t, "getblockheader", calls[1].Method)
	assert.JSONEq(t, `["00000000deadbeef", true]`, paramsJSON(t, calls[1].Params))
}

// case 7: a JSON-RPC error member, an HTTP 401 and an empty "generate" result each give an error,
// and none of them ever leaks the RPC password in the error text.
func TestRPCClient_ErrorsNeverLeakThePassword(t *testing.T) {
	t.Run("rpc error member", func(t *testing.T) {
		var mu sync.Mutex
		var calls []rpcCall
		srv := newBtcdMock(&calls, &mu, func(w http.ResponseWriter, call rpcCall) {
			writeRPCResponse(w, nil, nil, map[string]any{"code": -1, "message": "boom, " + rpcPass})
		})
		defer srv.Close()
		cert := writeCertFile(t, srv)
		client, err := miner.NewRPCClient(cfgFor(srv, cert))
		require.NoError(t, err)

		_, err = client.Generate(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), rpcPass)
	})

	t.Run("http 401", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		cert := writeCertFile(t, srv)
		client, err := miner.NewRPCClient(cfgFor(srv, cert))
		require.NoError(t, err)

		_, err = client.Generate(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), rpcPass)
	})

	t.Run("empty generate result", func(t *testing.T) {
		var mu sync.Mutex
		var calls []rpcCall
		srv := newBtcdMock(&calls, &mu, func(w http.ResponseWriter, call rpcCall) {
			writeRPCResponse(w, nil, []string{}, nil)
		})
		defer srv.Close()
		cert := writeCertFile(t, srv)
		client, err := miner.NewRPCClient(cfgFor(srv, cert))
		require.NoError(t, err)

		_, err = client.Generate(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), rpcPass)

		mu.Lock()
		defer mu.Unlock()
		assert.Len(t, calls, 1, "getblockheader must not be called after an empty generate result")
	})
}

// case 8: a server whose certificate is not the one configured in BTCD_RPC_CERT is rejected (TLS
// verification stays on; the client does not fall back to an insecure connection).
func TestRPCClient_RejectsAServerWithAnUnexpectedCertificate(t *testing.T) {
	var mu sync.Mutex
	var calls []rpcCall
	srv := newBtcdMock(&calls, &mu, nil)
	defer srv.Close()
	wrongCert := unrelatedCertFile(t)

	client, err := miner.NewRPCClient(cfgFor(srv, wrongCert))
	require.NoError(t, err, "building the client only parses the cert file, it does not dial yet")

	_, err = client.Generate(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), rpcPass)
	lowered := strings.ToLower(err.Error())
	assert.True(t, strings.Contains(lowered, "certificate") || strings.Contains(lowered, "x509"),
		"expected a TLS verification failure, got: %v", err)
}
