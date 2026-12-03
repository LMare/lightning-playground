package testsupport

import (
	"context"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	"github.com/stretchr/testify/mock"
)

// MockNodeInspector mocks port.NodeInspector.
type MockNodeInspector struct{ mock.Mock }

func (m *MockNodeInspector) GetSummary(ctx context.Context, id domain.NodeID) (domain.NodeSummary, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(domain.NodeSummary), args.Error(1)
}

func (m *MockNodeInspector) GetWalletState(ctx context.Context, id domain.NodeID) (domain.WalletState, error) {
	args := m.Called(ctx, id)
	state, _ := args.Get(0).(domain.WalletState)
	return state, args.Error(1)
}

func (m *MockNodeInspector) GetInfo(ctx context.Context, id domain.NodeID) (domain.NodeInfo, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(domain.NodeInfo), args.Error(1)
}

func (m *MockNodeInspector) UpdateAppearance(ctx context.Context, id domain.NodeID, alias, color string) error {
	return m.Called(ctx, id, alias, color).Error(0)
}

// MockChannelGateway mocks port.ChannelGateway.
type MockChannelGateway struct{ mock.Mock }

func (m *MockChannelGateway) AddPeer(ctx context.Context, id domain.NodeID, peer domain.PeerAddress) error {
	return m.Called(ctx, id, peer).Error(0)
}

func (m *MockChannelGateway) OpenChannel(ctx context.Context, id domain.NodeID, pubKey string, amount int64) error {
	return m.Called(ctx, id, pubKey, amount).Error(0)
}

func (m *MockChannelGateway) ListChannels(ctx context.Context, id domain.NodeID) ([]domain.Channel, error) {
	args := m.Called(ctx, id)
	channels, _ := args.Get(0).([]domain.Channel)
	return channels, args.Error(1)
}

func (m *MockChannelGateway) CloseChannel(ctx context.Context, id domain.NodeID, point domain.ChannelPoint, force bool) (string, error) {
	args := m.Called(ctx, id, point, force)
	return args.String(0), args.Error(1)
}

// MockPaymentGateway mocks port.PaymentGateway.
type MockPaymentGateway struct{ mock.Mock }

func (m *MockPaymentGateway) CreateInvoice(ctx context.Context, id domain.NodeID, memo string, amount int64) (string, error) {
	args := m.Called(ctx, id, memo, amount)
	return args.String(0), args.Error(1)
}

func (m *MockPaymentGateway) PayInvoice(ctx context.Context, id domain.NodeID, paymentRequest string) (port.PaymentProgress, error) {
	args := m.Called(ctx, id, paymentRequest)
	progress, _ := args.Get(0).(port.PaymentProgress)
	return progress, args.Error(1)
}

// MockWalletGateway mocks port.WalletGateway.
type MockWalletGateway struct{ mock.Mock }

func (m *MockWalletGateway) Unlock(ctx context.Context, id domain.NodeID, password []byte) error {
	return m.Called(ctx, id, password).Error(0)
}

func (m *MockWalletGateway) GetBalance(ctx context.Context, id domain.NodeID) (domain.Balance, error) {
	args := m.Called(ctx, id)
	b, _ := args.Get(0).(domain.Balance)
	return b, args.Error(1)
}

func (m *MockWalletGateway) Create(ctx context.Context, id domain.NodeID, password []byte) (domain.RecoverySeed, error) {
	args := m.Called(ctx, id, password)
	seed, _ := args.Get(0).(domain.RecoverySeed)
	return seed, args.Error(1)
}

func (m *MockWalletGateway) Restore(ctx context.Context, id domain.NodeID, password []byte, seed domain.RecoverySeed, recoveryWindow int32) error {
	return m.Called(ctx, id, password, seed, recoveryWindow).Error(0)
}

func (m *MockWalletGateway) SubscribeState(ctx context.Context, id domain.NodeID) (port.WalletStateStream, error) {
	args := m.Called(ctx, id)
	stream, _ := args.Get(0).(port.WalletStateStream)
	return stream, args.Error(1)
}

// MockPaymentNotifier mocks port.PaymentNotifier.
type MockPaymentNotifier struct{ mock.Mock }

func (m *MockPaymentNotifier) Watch(recipient domain.Recipient, progress port.PaymentProgress) {
	m.Called(recipient, progress)
}

// MockWalletStateStream mocks port.WalletStateStream.
type MockWalletStateStream struct{ mock.Mock }

func (m *MockWalletStateStream) Recv() (domain.WalletState, error) {
	args := m.Called()
	state, _ := args.Get(0).(domain.WalletState)
	return state, args.Error(1)
}

func (m *MockWalletStateStream) Close() error { return m.Called().Error(0) }

// MockNodeNotifier mocks port.NodeNotifier.
type MockNodeNotifier struct{ mock.Mock }

func (m *MockNodeNotifier) StateChanged(id domain.NodeID) { m.Called(id) }
func (m *MockNodeNotifier) Ready(recipient domain.Recipient, id domain.NodeID) {
	m.Called(recipient, id)
}
func (m *MockNodeNotifier) NotReady(recipient domain.Recipient, id domain.NodeID) {
	m.Called(recipient, id)
}

var (
	_ port.NodeInspector   = (*MockNodeInspector)(nil)
	_ port.ChannelGateway  = (*MockChannelGateway)(nil)
	_ port.PaymentGateway  = (*MockPaymentGateway)(nil)
	_ port.PaymentNotifier = (*MockPaymentNotifier)(nil)
	_ port.WalletGateway   = (*MockWalletGateway)(nil)
	_ port.NodeNotifier    = (*MockNodeNotifier)(nil)
)
