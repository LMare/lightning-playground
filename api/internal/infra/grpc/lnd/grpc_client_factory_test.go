package lnd_test

import (
	"os"
	"path/filepath"
	"testing"

	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wallet-unlock-ux case 9: State and WalletUnlocker are reached without a macaroon.
func TestNewClient_EmptyMacaroonPathSucceeds(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "tls.cert")
	require.NoError(t, os.WriteFile(certPath, []byte("not a real certificate, just readable"), 0o600))
	factory := lnd.NewGrpcClientFactory()

	client, err := factory.NewClient(lnd.NodeConnection{TLSCertPath: certPath, MacaroonPath: "", Address: "127.0.0.1:10009"})

	require.NoError(t, err)
	assert.NoError(t, client.Close())
}

// wallet-unlock-ux case 9: a non-empty but unreadable macaroon path still fails.
func TestNewClient_UnreadableMacaroonPathStillFails(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "tls.cert")
	require.NoError(t, os.WriteFile(certPath, []byte("not a real certificate, just readable"), 0o600))
	factory := lnd.NewGrpcClientFactory()

	_, err := factory.NewClient(lnd.NodeConnection{
		TLSCertPath:  certPath,
		MacaroonPath: filepath.Join(dir, "missing.macaroon"),
		Address:      "127.0.0.1:10009",
	})

	assert.Error(t, err)
}

// an unreadable certificate still fails, whatever the macaroon path (unaffected by this feature).
func TestNewClient_UnreadableCertStillFails(t *testing.T) {
	factory := lnd.NewGrpcClientFactory()

	_, err := factory.NewClient(lnd.NodeConnection{TLSCertPath: filepath.Join(t.TempDir(), "missing.cert"), MacaroonPath: "", Address: "127.0.0.1:10009"})

	assert.Error(t, err)
}
