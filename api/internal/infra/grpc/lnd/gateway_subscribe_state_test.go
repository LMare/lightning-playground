package lnd_test

import (
	"context"
	"errors"
	"io"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// wallet-unlock-ux: SubscribeState wraps the LND stream and maps each update with the existing
// toWalletState mapping (already covered exhaustively by TestGetWalletState_MapsEveryLndState).
func TestSubscribeState_MapsEachUpdate(t *testing.T) {
	gw, factory := newGateway()
	factory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{Updates: []*lnrpc.SubscribeStateResponse{
		{State: lnrpc.WalletState_UNLOCKED},
		{State: lnrpc.WalletState_SERVER_ACTIVE},
	}}, nil)

	stream, err := gw.SubscribeState(context.Background(), "lnd-0")
	require.NoError(t, err)
	defer stream.Close()

	first, err := stream.Recv()
	assert.NoError(t, err)
	assert.Equal(t, domain.WalletUnlocked, first)

	second, err := stream.Recv()
	assert.NoError(t, err)
	assert.Equal(t, domain.WalletServerActive, second)

	_, err = stream.Recv()
	assert.ErrorIs(t, err, io.EOF)
}

func TestSubscribeState_RecvErrorIsPropagated(t *testing.T) {
	gw, factory := newGateway()
	boom := errors.New("stream closed")
	factory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{RecvErr: boom}, nil)

	stream, err := gw.SubscribeState(context.Background(), "lnd-0")
	require.NoError(t, err)
	defer stream.Close()

	_, err = stream.Recv()
	assert.ErrorIs(t, err, boom)
}

func TestSubscribeState_OpenError(t *testing.T) {
	gw, factory := newGateway()
	factory.Err = errors.New("cannot dial")

	_, err := gw.SubscribeState(context.Background(), "lnd-0")

	assert.Error(t, err)
}
