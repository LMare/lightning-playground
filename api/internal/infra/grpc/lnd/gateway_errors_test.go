package lnd_test

import (
	"context"
	"io"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// erroringPaymentStream never yields a payment: Recv immediately fails with err.
type erroringPaymentStream struct {
	grpc.ServerStreamingClient[lnrpc.Payment]
	err error
}

func (s *erroringPaymentStream) Recv() (*lnrpc.Payment, error) { return nil, s.err }

// assertOnlySentinel checks that err matches want (nil meaning none) among the given sentinels,
// and none of the others.
func assertOnlySentinel(t *testing.T, err error, sentinels []error, want error) {
	t.Helper()
	for _, s := range sentinels {
		if s == want {
			assert.ErrorIs(t, err, s)
		} else {
			assert.NotErrorIs(t, err, s)
		}
	}
}

var paymentSentinels = []error{domain.ErrInvoiceExpired, domain.ErrInvoiceAlreadyPaid}

// ui-polish (I11), acceptance case 10: the payment stream error text is mapped to a domain
// sentinel; an unmapped text matches none, and io.EOF (end of stream) is never wrapped.
func TestPayInvoice_StreamErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		grpcErr  error
		sentinel error
	}{
		{"invoice expired", status.Error(codes.Unknown, "invoice expired. Valid until 2026-11-28 21:03:37 +0000 UTC"), domain.ErrInvoiceExpired},
		{"invoice already paid", status.Error(codes.Unknown, "invoice is already paid"), domain.ErrInvoiceAlreadyPaid},
		{"unmapped", status.Error(codes.Unknown, "some other LND text"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gw, factory := newGateway()
			factory.Router.On("EstimateRouteFee", mock.Anything, mock.Anything).Return(nil, assert.AnError)
			factory.Router.On("SendPaymentV2", mock.Anything, mock.Anything).Return(&erroringPaymentStream{err: c.grpcErr}, nil)

			progress, err := gw.PayInvoice(context.Background(), "lnd-0", "lnbc1")
			require.NoError(t, err)

			_, recvErr := progress.Recv()
			assert.Error(t, recvErr)
			assertOnlySentinel(t, recvErr, paymentSentinels, c.sentinel)
		})
	}
}

func TestPayInvoice_StreamEOFStaysUnwrapped(t *testing.T) {
	gw, factory := newGateway()
	factory.Router.On("EstimateRouteFee", mock.Anything, mock.Anything).Return(nil, assert.AnError)
	factory.Router.On("SendPaymentV2", mock.Anything, mock.Anything).Return(&testsupport.PaymentStream{}, nil)

	progress, err := gw.PayInvoice(context.Background(), "lnd-0", "lnbc1")
	require.NoError(t, err)

	_, recvErr := progress.Recv()
	assert.ErrorIs(t, recvErr, io.EOF)
}

// ui-polish (I11), acceptance case 11: a FAILED payment maps each lnrpc.PaymentFailureReason_*
// to its domain.PaymentFailureReason.
func TestPayInvoice_FailureReasonMapping(t *testing.T) {
	cases := []struct {
		reason lnrpc.PaymentFailureReason
		want   string
	}{
		{lnrpc.PaymentFailureReason_FAILURE_REASON_NONE, ""},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_TIMEOUT, "timeout"},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_NO_ROUTE, "no_route"},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_ERROR, "error"},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_INCORRECT_PAYMENT_DETAILS, "incorrect_payment_details"},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_INSUFFICIENT_BALANCE, "insufficient_balance"},
		{lnrpc.PaymentFailureReason_FAILURE_REASON_CANCELED, "canceled"},
	}
	for _, c := range cases {
		t.Run(c.reason.String(), func(t *testing.T) {
			gw, factory := newGateway()
			factory.Router.On("EstimateRouteFee", mock.Anything, mock.Anything).Return(nil, assert.AnError)
			factory.Router.On("SendPaymentV2", mock.Anything, mock.Anything).Return(&testsupport.PaymentStream{Payments: []*lnrpc.Payment{
				{ValueSat: 10, Status: lnrpc.Payment_FAILED, FailureReason: c.reason},
			}}, nil)

			progress, err := gw.PayInvoice(context.Background(), "lnd-0", "lnbc1")
			require.NoError(t, err)

			update, err := progress.Recv()
			require.NoError(t, err)
			assert.Equal(t, domain.PaymentFailed, update.Status)
			assert.Equal(t, domain.PaymentFailureReason(c.want), update.FailureReason)
		})
	}
}

var peerSentinels = []error{domain.ErrPeerAlreadyConnected, domain.ErrPeerUnreachable}

// ui-polish (I11), acceptance case 12 (ConnectPeer half): the LND error text is mapped to a
// domain sentinel; other errors stay unmapped.
func TestAddPeer_ErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		grpcErr  error
		sentinel error
	}{
		{"already connected", status.Error(codes.Unknown, "already connected to peer"), domain.ErrPeerAlreadyConnected},
		{"connection refused", status.Error(codes.Unknown, "dial tcp 10.0.0.1:9735: connect: connection refused"), domain.ErrPeerUnreachable},
		{"i/o timeout", status.Error(codes.Unknown, "dial tcp 10.0.0.1:9735: i/o timeout"), domain.ErrPeerUnreachable},
		{"no route to host", status.Error(codes.Unknown, "dial tcp: no route to host"), domain.ErrPeerUnreachable},
		{"no such host", status.Error(codes.Unknown, "dial tcp: lookup nope: no such host"), domain.ErrPeerUnreachable},
		{"unmapped", status.Error(codes.Unknown, "something else"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gw, factory := newGateway()
			factory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(nil, c.grpcErr)

			err := gw.AddPeer(context.Background(), "lnd-0", domain.PeerAddress{PubKey: "02ab", Host: "h:9735"})

			assert.Error(t, err)
			assertOnlySentinel(t, err, peerSentinels, c.sentinel)
		})
	}
}

var channelSentinels = []error{domain.ErrInsufficientFunds, domain.ErrPeerNotOnline}

// ui-polish (I11), acceptance case 12 (OpenChannelSync half).
func TestOpenChannel_ErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		grpcErr  error
		sentinel error
	}{
		{"insufficient funds", status.Error(codes.Unknown, "not enough witness outputs to create funding transaction"), domain.ErrInsufficientFunds},
		{"peer not online", status.Error(codes.Unknown, "peer 02ab... is not online"), domain.ErrPeerNotOnline},
		{"unmapped", status.Error(codes.Unknown, "something else"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gw, factory := newGateway()
			factory.Lightning.On("OpenChannelSync", mock.Anything, mock.Anything).Return(nil, c.grpcErr)

			err := gw.OpenChannel(context.Background(), "lnd-0", "02ab", 5000)

			assert.Error(t, err)
			assertOnlySentinel(t, err, channelSentinels, c.sentinel)
		})
	}
}
