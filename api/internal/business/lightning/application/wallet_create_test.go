package application_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func newCreateService() (*application.NodeService, *testsupport.MockNodeInspector, *testsupport.MockWalletGateway, *testsupport.MockNodeNotifier) {
	inspector, wallet, notifier := &testsupport.MockNodeInspector{}, &testsupport.MockWalletGateway{}, &testsupport.MockNodeNotifier{}
	return application.NewNodeService(&testsupport.MockNodeRepository{}, inspector, wallet, notifier), inspector, wallet, notifier
}

// wallet-unlock-ux case 22: the password is validated before any port is called.
func TestCreateWallet_ValidationBeforeAnyPortCall(t *testing.T) {
	cases := map[string]struct{ password, confirm []byte }{
		"missing":   {nil, nil},
		"too short": {[]byte("short12"), []byte("short12")}, // 7 bytes
		"mismatch":  {[]byte("Sup3r-S3cret"), []byte("other-password")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			svc, inspector, wallet, _ := newCreateService()
			recipient, err := domain.NewRecipient("session", "tab")
			require.NoError(t, err)

			_, err = svc.CreateWallet(context.Background(), recipient, "lnd-0", c.password, c.confirm)

			assert.Error(t, err)
			inspector.AssertNotCalled(t, "GetWalletState", mock.Anything, mock.Anything)
			wallet.AssertNotCalled(t, "Create", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

// wallet-unlock-ux case 22/4: a state other than non_existing gives ErrWalletAlreadyExists.
func TestCreateWallet_AlreadyExists(t *testing.T) {
	for _, state := range []domain.WalletState{domain.WalletLocked, domain.WalletServerActive} {
		t.Run(string(state), func(t *testing.T) {
			svc, inspector, wallet, _ := newCreateService()
			recipient, err := domain.NewRecipient("session", "tab")
			require.NoError(t, err)
			inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(state, nil)

			_, err = svc.CreateWallet(context.Background(), recipient, "lnd-0", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"))

			assert.ErrorIs(t, err, domain.ErrWalletAlreadyExists)
			wallet.AssertNotCalled(t, "Create", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

// wallet-unlock-ux case 22/4: a GetWalletState error is returned as is.
func TestCreateWallet_StateErrorIsPropagated(t *testing.T) {
	svc, inspector, wallet, _ := newCreateService()
	recipient, err := domain.NewRecipient("session", "tab")
	require.NoError(t, err)
	boom := errors.New("unreachable")
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletState(""), boom)

	_, err = svc.CreateWallet(context.Background(), recipient, "lnd-0", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"))

	assert.ErrorIs(t, err, boom)
	wallet.AssertNotCalled(t, "Create", mock.Anything, mock.Anything, mock.Anything)
}

// wallet-unlock-ux case 22: on a non_existing node, CreateWallet calls the gateway with the
// password and returns the seed it gives back.
func TestCreateWallet_SuccessCallsCreateWithThePassword(t *testing.T) {
	svc, inspector, wallet, notifier := newCreateService()
	recipient, err := domain.NewRecipient("session", "tab")
	require.NoError(t, err)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletNonExisting, nil)
	words := make([]string, 24)
	for i := range words {
		words[i] = fmt.Sprintf("word%02d", i)
	}
	seed, err := domain.NewRecoverySeed(words)
	require.NoError(t, err)
	wallet.On("Create", mock.Anything, domain.NodeID("lnd-0"), []byte("Sup3r-S3cret")).Return(seed, nil)
	// the follow starts right after: stub it permissively, it is exercised by follow_test.go
	wallet.On("SubscribeState", mock.Anything, mock.Anything).Return(nil, errors.New("no follow needed in this test")).Maybe()
	notifier.On("StateChanged", mock.Anything).Return().Maybe()
	notifier.On("NotReady", mock.Anything, mock.Anything).Return().Maybe()

	got, err := svc.CreateWallet(context.Background(), recipient, "lnd-0", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"))

	assert.NoError(t, err)
	assert.Equal(t, seed, got)
	wallet.AssertCalled(t, "Create", mock.Anything, domain.NodeID("lnd-0"), []byte("Sup3r-S3cret"))
}

// wallet-unlock-ux case 22/5: a gateway error on Create is returned as is, and never follows.
func TestCreateWallet_GatewayErrorIsPropagated(t *testing.T) {
	svc, inspector, wallet, _ := newCreateService()
	recipient, err := domain.NewRecipient("session", "tab")
	require.NoError(t, err)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletNonExisting, nil)
	boom := errors.New("boom")
	wallet.On("Create", mock.Anything, mock.Anything, mock.Anything).Return(domain.RecoverySeed{}, boom)

	_, err = svc.CreateWallet(context.Background(), recipient, "lnd-0", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"))

	assert.ErrorIs(t, err, boom)
	wallet.AssertNotCalled(t, "SubscribeState", mock.Anything, mock.Anything)
}
