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

// calledMethod reports whether a mock.Mock recorded a call to method, whatever its arguments.
func calledMethod(calls []mock.Call, method string) bool {
	for _, c := range calls {
		if c.Method == method {
			return true
		}
	}
	return false
}

// newFollowService builds a NodeService with short follow timings, so the goroutine-driven tests
// below do not wait for the production defaults (2 min timeout, 1 s probe interval).
func newFollowService() (*application.NodeService, *testsupport.MockNodeInspector, *testsupport.MockWalletGateway, *testsupport.MockNodeNotifier) {
	inspector, wallet, notifier := &testsupport.MockNodeInspector{}, &testsupport.MockWalletGateway{}, &testsupport.MockNodeNotifier{}
	svc := application.NewNodeService(&testsupport.MockNodeRepository{}, inspector, wallet, notifier)
	application.SetFollowTimings(svc, 300*time.Millisecond, 5*time.Millisecond)
	return svc, inspector, wallet, notifier
}

func followRecipient(t *testing.T) domain.Recipient {
	t.Helper()
	r, err := domain.NewRecipient("session", "tab")
	require.NoError(t, err)
	return r
}

// waitForTerminal waits until the follow reaches a terminal notification (Ready or NotReady).
func waitForTerminal(t *testing.T, notifier *testsupport.MockNodeNotifier) {
	t.Helper()
	require.Eventually(t, func() bool {
		return calledMethod(notifier.Calls, "Ready") || calledMethod(notifier.Calls, "NotReady")
	}, time.Second, 5*time.Millisecond, "the follow never reached a terminal notification")
}

// unlockToTriggerFollow unlocks a locked node, which starts the follow on success.
func unlockToTriggerFollow(t *testing.T, svc *application.NodeService, inspector *testsupport.MockNodeInspector, wallet *testsupport.MockWalletGateway, recipient domain.Recipient) {
	t.Helper()
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletLocked, nil)
	wallet.On("Unlock", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	require.NoError(t, svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("pwd")))
}

// wallet-unlock-ux case 22: the follow stops at server_active once the probe succeeds, and
// retries the probe until it does.
func TestFollow_ProbeRetriesUntilSuccess(t *testing.T) {
	svc, inspector, wallet, notifier := newFollowService()
	recipient := followRecipient(t)
	stream := &testsupport.MockWalletStateStream{}
	stream.On("Recv").Return(domain.WalletServerActive, nil).Once()
	stream.On("Close").Return(nil)
	wallet.On("SubscribeState", mock.Anything, mock.Anything).Return(stream, nil)
	notifier.On("StateChanged", domain.NodeID("lnd-0")).Return()
	notifier.On("Ready", recipient, domain.NodeID("lnd-0")).Return()
	inspector.On("GetInfo", mock.Anything, mock.Anything).Return(domain.NodeInfo{}, errors.New("not ready")).Twice()
	inspector.On("GetInfo", mock.Anything, mock.Anything).Return(domain.NodeInfo{}, nil).Once()

	unlockToTriggerFollow(t, svc, inspector, wallet, recipient)
	waitForTerminal(t, notifier)

	notifier.AssertCalled(t, "Ready", recipient, domain.NodeID("lnd-0"))
	notifier.AssertNotCalled(t, "NotReady", mock.Anything, mock.Anything)
	inspector.AssertNumberOfCalls(t, "GetInfo", 3)
	stream.AssertNumberOfCalls(t, "Recv", 1)
	require.Eventually(t, func() bool { return calledMethod(stream.Calls, "Close") },
		time.Second, 5*time.Millisecond, "the stream must always be closed")
}

// wallet-unlock-ux case 22: a timeout (the probe never succeeds) gives NotReady, and still closes
// the stream.
func TestFollow_TimeoutGivesNotReady(t *testing.T) {
	svc, inspector, wallet, notifier := newFollowService()
	recipient := followRecipient(t)
	stream := &testsupport.MockWalletStateStream{}
	stream.On("Recv").Return(domain.WalletServerActive, nil).Once()
	stream.On("Close").Return(nil)
	wallet.On("SubscribeState", mock.Anything, mock.Anything).Return(stream, nil)
	notifier.On("StateChanged", domain.NodeID("lnd-0")).Return()
	notifier.On("NotReady", recipient, domain.NodeID("lnd-0")).Return()
	inspector.On("GetInfo", mock.Anything, mock.Anything).Return(domain.NodeInfo{}, errors.New("never ready"))

	unlockToTriggerFollow(t, svc, inspector, wallet, recipient)
	waitForTerminal(t, notifier)

	notifier.AssertCalled(t, "NotReady", recipient, domain.NodeID("lnd-0"))
	notifier.AssertNotCalled(t, "Ready", mock.Anything, mock.Anything)
	require.Eventually(t, func() bool { return calledMethod(stream.Calls, "Close") },
		time.Second, 5*time.Millisecond, "the stream must always be closed")
}

// wallet-unlock-ux case 22: a failing unlock never starts the follow.
func TestFollow_NotStartedWhenUnlockFails(t *testing.T) {
	svc, inspector, wallet, _ := newFollowService()
	recipient := followRecipient(t)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletLocked, nil)
	wallet.On("Unlock", mock.Anything, mock.Anything, mock.Anything).Return(domain.ErrInvalidWalletPassword)

	err := svc.UnlockWallet(context.Background(), recipient, "lnd-0", []byte("bad"))

	assert.ErrorIs(t, err, domain.ErrInvalidWalletPassword)
	time.Sleep(50 * time.Millisecond) // the follow would start a goroutine; give it a chance to (not) run
	wallet.AssertNotCalled(t, "SubscribeState", mock.Anything, mock.Anything)
}

// wallet-unlock-ux case 22: a failing creation never starts the follow.
func TestFollow_NotStartedWhenCreateFails(t *testing.T) {
	svc, inspector, wallet, _ := newFollowService()
	recipient := followRecipient(t)
	inspector.On("GetWalletState", mock.Anything, mock.Anything).Return(domain.WalletNonExisting, nil)
	wallet.On("Create", mock.Anything, mock.Anything, mock.Anything).Return(domain.RecoverySeed{}, errors.New("boom"))

	_, err := svc.CreateWallet(context.Background(), recipient, "lnd-0", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"))

	assert.Error(t, err)
	time.Sleep(50 * time.Millisecond)
	wallet.AssertNotCalled(t, "SubscribeState", mock.Anything, mock.Anything)
}
