package port

import (
	"context"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
)

// NodeInspector is the outbound port to read and configure a Lightning node.
type NodeInspector interface {
	GetSummary(ctx context.Context, id domain.NodeID) (domain.NodeSummary, error)
	// GetWalletState returns the wallet state. An error means the node could not be queried.
	GetWalletState(ctx context.Context, id domain.NodeID) (domain.WalletState, error)
	GetInfo(ctx context.Context, id domain.NodeID) (domain.NodeInfo, error)
	UpdateAppearance(ctx context.Context, id domain.NodeID, alias, color string) error
}

// WalletGateway is the outbound port to manage the wallet of a node.
type WalletGateway interface {
	// Unlock decrypts the wallet. It returns domain.ErrInvalidWalletPassword,
	// domain.ErrWalletNotLocked or domain.ErrWalletNotCreated, or another error if the node is unreachable.
	Unlock(ctx context.Context, id domain.NodeID, password []byte) error
	// GetBalance returns the on-chain and channel balances. An error means the node could not be queried.
	GetBalance(ctx context.Context, id domain.NodeID) (domain.Balance, error)
	// Create generates a seed and initialises the wallet with it and the password (no aezeed
	// passphrase). It returns domain.ErrWalletAlreadyExists, or another error if the node is unreachable.
	Create(ctx context.Context, id domain.NodeID, password []byte) (domain.RecoverySeed, error)
	// Restore initialises the wallet from an existing seed (no aezeed passphrase); the node then
	// scans the chain for its past funds, looking recoveryWindow addresses ahead. It returns
	// domain.ErrWalletAlreadyExists, or another error if the node is unreachable or refuses the seed.
	Restore(ctx context.Context, id domain.NodeID, password []byte, seed domain.RecoverySeed, recoveryWindow int32) error
	// SubscribeState streams the wallet state (current one first) until ctx ends; the caller must Close it.
	SubscribeState(ctx context.Context, id domain.NodeID) (WalletStateStream, error)
}

// WalletStateStream yields wallet state updates; Recv returns io.EOF at the end.
type WalletStateStream interface {
	Recv() (domain.WalletState, error)
	Close() error
}

// NodeNotifier tells the browsers about node state changes. Best effort, never blocks.
type NodeNotifier interface {
	StateChanged(id domain.NodeID)                         // every client: refresh what shows this node
	Ready(recipient domain.Recipient, id domain.NodeID)    // the initiator: the node can be used
	NotReady(recipient domain.Recipient, id domain.NodeID) // the initiator: the follow ended without a usable node
}

// ChannelGateway is the outbound port to connect a node to the network.
type ChannelGateway interface {
	AddPeer(ctx context.Context, id domain.NodeID, peer domain.PeerAddress) error
	OpenChannel(ctx context.Context, id domain.NodeID, peerPubKeyHex string, amountSat int64) error
	// ListChannels returns the open channels then the pending ones (open, closing, force closing).
	ListChannels(ctx context.Context, id domain.NodeID) ([]domain.Channel, error)
	// CloseChannel starts the close and returns the closing transaction id once LND has broadcast it.
	CloseChannel(ctx context.Context, id domain.NodeID, point domain.ChannelPoint, force bool) (string, error)
}

// GraphGateway is the outbound port to read the channel graph known by a node.
type GraphGateway interface {
	// DescribeGraph returns the announced graph plus the node's own private channels. Its channels
	// carry no balance.
	DescribeGraph(ctx context.Context, id domain.NodeID) (domain.NetworkGraph, error)
}

// PaymentGateway is the outbound port to receive and send payments.
type PaymentGateway interface {
	// CreateInvoice returns the payment request of a short-lived invoice.
	CreateInvoice(ctx context.Context, id domain.NodeID, memo string, amountSat int64) (string, error)
	// PayInvoice starts the payment and returns its progress. The caller must Close it.
	PayInvoice(ctx context.Context, id domain.NodeID, paymentRequest string) (PaymentProgress, error)
}

// PaymentProgress yields the updates of a running payment; Recv returns io.EOF at the end.
type PaymentProgress interface {
	Recv() (domain.PaymentUpdate, error)
	Close() error
}

// PaymentNotifier is the outbound port used to tell the user about a payment progress.
type PaymentNotifier interface {
	// Watch consumes the progress asynchronously, tells the recipient about it and closes it when
	// finished.
	Watch(recipient domain.Recipient, progress PaymentProgress)
}
