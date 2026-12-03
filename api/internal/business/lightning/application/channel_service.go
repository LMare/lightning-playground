package application

import (
	"context"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// ChannelServiceOption configures a ChannelService.
type ChannelServiceOption func(*ChannelService)

// WithPeerLabels gives the service the store of the peer labels.
func WithPeerLabels(labels port.PeerLabelRepository) ChannelServiceOption {
	return func(s *ChannelService) { s.labels = labels }
}

func NewChannelService(channels port.ChannelGateway, payments port.PaymentGateway, notifier port.PaymentNotifier, opts ...ChannelServiceOption) *ChannelService {
	s := &ChannelService{channels: channels, payments: payments, notifier: notifier}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ChannelService is the use case set about peers, channels, invoices and payments.
type ChannelService struct {
	channels port.ChannelGateway
	payments port.PaymentGateway
	notifier port.PaymentNotifier
	labels   port.PeerLabelRepository
}

// ListPeerLabels returns every peer label.
func (s *ChannelService) ListPeerLabels(ctx context.Context) ([]domain.PeerLabel, error) {
	if s.labels == nil {
		return []domain.PeerLabel{}, nil
	}
	return s.labels.FindAll(ctx)
}

// SetPeerLabel names a peer, replacing its previous label.
func (s *ChannelService) SetPeerLabel(ctx context.Context, rawPubKey, rawLabel string) error {
	pubKey, err := domain.ParsePeerPubKey(rawPubKey)
	if err != nil {
		return err
	}
	label, err := domain.ParsePeerLabel(rawLabel)
	if err != nil {
		return err
	}
	return s.labels.Save(ctx, domain.PeerLabel{PubKey: pubKey, Label: label})
}

// RemovePeerLabel removes the label of a peer; a peer without label is left as it is.
func (s *ChannelService) RemovePeerLabel(ctx context.Context, rawPubKey string) error {
	pubKey, err := domain.ParsePeerPubKey(rawPubKey)
	if err != nil {
		return err
	}
	return s.labels.Delete(ctx, pubKey)
}

// AddPeer connects the node to the peer described by a "<pubkey>@<host>" URI.
func (s *ChannelService) AddPeer(ctx context.Context, id domain.NodeID, uri string) error {
	peer, err := domain.ParsePeerAddress(uri)
	if err != nil {
		return err
	}
	return s.channels.AddPeer(ctx, id, peer)
}

// OpenChannel opens a channel of amountSat with the peer.
func (s *ChannelService) OpenChannel(ctx context.Context, id domain.NodeID, peerPubKeyHex string, amountSat int64) error {
	if amountSat <= 0 {
		return domain.ErrInvalidAmount
	}
	return s.channels.OpenChannel(ctx, id, peerPubKeyHex, amountSat)
}

// CreateInvoice returns the payment request of a new invoice.
func (s *ChannelService) CreateInvoice(ctx context.Context, id domain.NodeID, memo string, amountSat int64) (string, error) {
	if amountSat <= 0 {
		return "", domain.ErrInvalidAmount
	}
	return s.payments.CreateInvoice(ctx, id, memo, amountSat)
}

// Pay starts the payment of an invoice; its progress is reported asynchronously to the recipient.
func (s *ChannelService) Pay(ctx context.Context, recipient domain.Recipient, id domain.NodeID, paymentRequest string) error {
	progress, err := s.payments.PayInvoice(ctx, id, paymentRequest)
	if err != nil {
		return err
	}
	s.notifier.Watch(recipient, progress)
	return nil
}

// ListChannels returns the open and pending channels of the node.
func (s *ChannelService) ListChannels(ctx context.Context, id domain.NodeID) ([]domain.Channel, error) {
	channels, err := s.channels.ListChannels(ctx, id)
	if err != nil || s.labels == nil {
		return channels, err
	}
	labels, err := s.labels.FindAll(ctx)
	if err != nil {
		// the labels only decorate the list: show the channels without them
		log.Printf("[ERROR] reading the peer labels: %v", err)
		return channels, nil
	}
	byKey := make(map[domain.PeerPubKey]string, len(labels))
	for _, l := range labels {
		byKey[l.PubKey] = l.Label
	}
	for i := range channels {
		if key, err := domain.ParsePeerPubKey(channels[i].RemotePubKey); err == nil {
			channels[i].PeerLabel = byKey[key]
		}
	}
	return channels, nil
}

// CloseChannel closes the channel identified by its channel point, cooperatively or by force,
// and returns the closing transaction id.
func (s *ChannelService) CloseChannel(ctx context.Context, id domain.NodeID, rawPoint string, force bool) (string, error) {
	point, err := domain.ParseChannelPoint(rawPoint)
	if err != nil {
		return "", err
	}
	channels, err := s.channels.ListChannels(ctx, id)
	if err != nil {
		return "", err
	}
	var target *domain.Channel
	for i := range channels {
		if channels[i].Point == point {
			target = &channels[i]
			break
		}
	}
	switch {
	case target == nil:
		return "", domain.ErrChannelNotFound
	case !target.IsClosable():
		return "", domain.ErrChannelNotClosable
	case !force && target.Status == domain.ChannelInactive:
		return "", domain.ErrChannelPeerOffline
	}
	return s.channels.CloseChannel(ctx, id, point, force)
}
