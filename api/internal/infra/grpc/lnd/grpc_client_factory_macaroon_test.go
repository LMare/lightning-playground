package lnd_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

// macaroonServer is an LND answering GetInfo, which keeps the macaroons it receives.
type macaroonServer struct {
	lnrpc.UnimplementedLightningServer
	received chan []string
}

func (s macaroonServer) GetInfo(ctx context.Context, _ *lnrpc.GetInfoRequest) (*lnrpc.GetInfoResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.received <- md.Get("macaroon")
	return &lnrpc.GetInfoResponse{}, nil
}

// startTLSNode serves the fake LND on the loopback, and returns its address and certificate file.
func startTLSNode(t *testing.T) (macaroonServer, string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:         true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	certPath := filepath.Join(t.TempDir(), "tls.cert")
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))

	node := macaroonServer{received: make(chan []string, 1)}
	server := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key})))
	lnrpc.RegisterLightningServer(server, node)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return node, listener.Addr().String(), certPath
}

// users-admin 1c: what reaches LND is the baked macaroon when the connection carries one, whatever
// the macaroon file says; the file otherwise.
func TestNewClient_SendsTheMacaroonOfTheConnection(t *testing.T) {
	node, address, certPath := startTLSNode(t)
	adminFile := filepath.Join(t.TempDir(), "admin.macaroon")
	require.NoError(t, os.WriteFile(adminFile, []byte("admin-bytes"), 0o600))
	baked := []byte{0x02, 0x00, 0xff, 'b', 'a', 'k', 'e', 'd'}

	for name, c := range map[string]struct {
		path     string
		macaroon []byte
		sent     []byte
	}{
		"the file":                   {adminFile, nil, []byte("admin-bytes")},
		"the bytes":                  {"", baked, baked},
		"the bytes over a file":      {adminFile, baked, baked},
		"the bytes, file not there":  {adminFile + ".missing", baked, baked},
		"nothing without a macaroon": {"", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			client, err := lnd.NewGrpcClientFactory().NewClient(lnd.NodeConnection{
				TLSCertPath: certPath, MacaroonPath: c.path, Macaroon: c.macaroon, Address: address,
			})
			require.NoError(t, err)
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			_, err = client.GetLightningClient().GetInfo(ctx, &lnrpc.GetInfoRequest{})

			require.NoError(t, err)
			received := <-node.received
			if c.sent == nil {
				assert.Empty(t, received)
				return
			}
			assert.Equal(t, []string{hex.EncodeToString(c.sent)}, received)
		})
	}
}
