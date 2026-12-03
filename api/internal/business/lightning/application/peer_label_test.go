package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/application"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// users-admin phase 2: peer labels.

// failingPeerLabels is a label store that cannot be read.
type failingPeerLabels struct{ port.PeerLabelRepository }

func (failingPeerLabels) FindAll(context.Context) ([]domain.PeerLabel, error) {
	return []domain.PeerLabel(nil), errors.New("database down")
}

// Labels are an addition to the channel list: without them, the channels are still listed.
func TestListChannels_UnreadableLabelsDoNotHideTheChannels(t *testing.T) {
	channels := &testsupport.MockChannelGateway{}
	want := []domain.Channel{chanWith(domain.ChannelActive)}
	want[0].RemotePubKey = "02ab"
	channels.On("ListChannels", mock.Anything, domain.NodeID("lnd-0")).Return(want, nil)
	svc := application.NewChannelService(channels, &testsupport.MockPaymentGateway{}, &testsupport.MockPaymentNotifier{},
		application.WithPeerLabels(failingPeerLabels{}))

	got, err := svc.ListChannels(context.Background(), "lnd-0")

	require.NoError(t, err)
	assert.Equal(t, want, got)
}
