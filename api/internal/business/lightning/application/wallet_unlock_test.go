package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func newUnlockService() (*application.NodeService, *testsupport.MockNodeInspector, *testsupport.MockWalletGateway, *testsupport.MockNodeNotifier) {
	inspector, wallet, notifier := &testsupport.MockNodeInspector{}, &testsupport.MockWalletGateway{}, &testsupport.MockNodeNotifier{}
	return application.NewNodeService(&testsupport.MockNodeRepository{}, inspector, wallet, notifier), inspector, wallet, notifier
}

func unlockRecipient(t *testing.T) domain.Recipient {
	t.Helper()
	r, err := domain.NewRecipient("session", "tab")
	require.NoError(t, err)
	return r
}

func TestUnlockWallet_EmptyPassword(t *testing.T) {
	for _, pwd := range [][]byte{nil, {}} {
		svc, inspector, wallet, _ := newUnlockService()
		recipient := unlockRecipient(t)

		err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", pwd)

		assert.ErrorIs(t, err, domain.ErrWalletPasswordRequired)
		inspector.AssertNotCalled(t, "GetWalletState", mock.Anything, mock.Anything)
		wallet.AssertNotCalled(t, "Unlock", mock.Anything, mock.Anything, mock.Anything)
	}
}

// wallet-unlock-ux case 16/22: a successful unlock starts the follow (SubscribeState), which the
// application-level unit tests of the follow itself (follow_test.go) exercise in depth.
func TestUnlockWallet_LockedCallsTheGatewayWithExactArguments(t *testing.T) {
	svc, inspector, wallet, notifier := newUnlockService()
	recipient := unlockRecipient(t)
	inspector.On("GetWalletState", mock.Anything, domain.NodeID("lnd-0")).Return(domain.WalletLocked, nil)
	boom := errors.New("gateway result")
	wallet.On("Unlock", mock.Anything, domain.NodeID("lnd-0"), []byte("s3cret")).Return(boom).Once()

	err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("s3cret"))

	assert.Same(t, boom, err)
	wallet.AssertExpectations(t)

	// a second, successful call must start the follow: SubscribeState is eventually called
	stream := &testsupport.MockWalletStateStream{}
	stream.On("Recv").Return(domain.WalletServerActive, nil).Once()
	stream.On("Close").Return(nil)
	wallet.On("SubscribeState", mock.Anything, domain.NodeID("lnd-0")).Return(stream, nil)
	wallet.On("Unlock", mock.Anything, domain.NodeID("lnd-0"), []byte("s3cret")).Return(nil).Once()
	notifier.On("StateChanged", domain.NodeID("lnd-0")).Return()
	notifier.On("Ready", recipient, domain.NodeID("lnd-0")).Return()
	inspector.On("GetInfo", mock.Anything, mock.Anything).Return(domain.NodeInfo{}, nil)

	assert.NoError(t, svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("s3cret")))
	require.Eventually(t, func() bool { return calledMethod(wallet.Calls, "SubscribeState") },
		time.Second, 5*time.Millisecond, "a successful unlock must start the follow")
}

func TestUnlockWallet_NotLockedStates(t *testing.T) {
	for _, st := range []domain.WalletState{domain.WalletServerActive, domain.WalletRPCActive, domain.WalletUnlocked, domain.WalletWaitingToStart} {
		svc, inspector, wallet, _ := newUnlockService()
		recipient := unlockRecipient(t)
		inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(st, nil)

		err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("pwd"))

		assert.ErrorIs(t, err, domain.ErrWalletNotLocked, string(st))
		wallet.AssertNotCalled(t, "Unlock", mock.Anything, mock.Anything, mock.Anything)
	}
}

func TestUnlockWallet_NonExisting(t *testing.T) {
	svc, inspector, wallet, _ := newUnlockService()
	recipient := unlockRecipient(t)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletNonExisting, nil)

	err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("pwd"))

	assert.ErrorIs(t, err, domain.ErrWalletNotCreated)
	wallet.AssertNotCalled(t, "Unlock", mock.Anything, mock.Anything, mock.Anything)
}

func TestUnlockWallet_StateError(t *testing.T) {
	svc, inspector, wallet, _ := newUnlockService()
	recipient := unlockRecipient(t)
	boom := errors.New("unreachable")
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletState(""), boom)

	err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("pwd"))

	assert.ErrorIs(t, err, boom)
	wallet.AssertNotCalled(t, "Unlock", mock.Anything, mock.Anything, mock.Anything)
}

func TestUnlockWallet_InvalidPasswordIsPropagated(t *testing.T) {
	svc, inspector, wallet, _ := newUnlockService()
	recipient := unlockRecipient(t)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletLocked, nil)
	wallet.On("Unlock", mock.Anything, mock.Anything, mock.Anything).Return(domain.ErrInvalidWalletPassword)

	err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("bad"))

	assert.ErrorIs(t, err, domain.ErrInvalidWalletPassword)
}
