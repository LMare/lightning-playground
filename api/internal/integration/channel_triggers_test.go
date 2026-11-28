package integration

import (
	"net/http"
	"net/url"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

const (
	openChannelPath = "/api/v1/lightning/channel"
	addPeerPath     = "/api/v1/lightning/peer"
)

func openChannelForm(amount string) url.Values {
	return url.Values{"id": {"lnd-0"}, "pubKey": {"02ab"}, "amount": {amount}}
}

func addPeerForm(uri string) url.Values {
	return url.Values{"id": {"lnd-0"}, "uri": {uri}}
}

// refonte-ihm case 13: a channel opened from the page refreshes the screen.
func TestOpenChannel_HTMXSuccessTriggersChannelOpened(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.GrpcFactory.Lightning.On("OpenChannelSync", mock.Anything, mock.Anything).Return(&lnrpc.ChannelPoint{}, nil)

	htmx := doHTMX(h, http.MethodPost, openChannelPath, openChannelForm("100000"))
	assert.Equal(t, "channel-opened", htmx.Header().Get("HX-Trigger"))
	assert.Contains(t, htmx.Body.String(), "✅")

	plain := doPlain(h, http.MethodPost, openChannelPath, openChannelForm("100000"))
	assert.Equal(t, http.StatusNoContent, plain.Code)
	assert.Empty(t, plain.Header().Get("HX-Trigger"))
}

// refonte-ihm case 13
func TestOpenChannel_HTMXFailureDoesNotTrigger(t *testing.T) {
	cases := map[string]url.Values{
		"amount not a number": openChannelForm("abc"),
		"negative amount":     openChannelForm("-1"),
		"invalid id":          {"id": {"bad id"}, "pubKey": {"02ab"}, "amount": {"100000"}},
		"LND error":           openChannelForm("100000"),
	}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.GrpcFactory.Lightning.On("OpenChannelSync", mock.Anything, mock.Anything).Return(nil, assert.AnError)

			rr := doHTMX(h, http.MethodPost, openChannelPath, form)

			assert.Empty(t, rr.Header().Get("HX-Trigger"))
			assert.Contains(t, rr.Body.String(), "❌")
			if name != "LND error" {
				h.GrpcFactory.Lightning.AssertNotCalled(t, "OpenChannelSync", mock.Anything, mock.Anything)
			}
		})
	}
}

// refonte-ihm case 14: a peer added from the page refreshes the node info.
func TestAddPeer_HTMXSuccessTriggersPeerAdded(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.GrpcFactory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(&lnrpc.ConnectPeerResponse{}, nil)

	htmx := doHTMX(h, http.MethodPost, addPeerPath, addPeerForm("02ab@h:9735"))
	assert.Equal(t, "peer-added", htmx.Header().Get("HX-Trigger"))

	plain := doPlain(h, http.MethodPost, addPeerPath, addPeerForm("02ab@h:9735"))
	assert.Equal(t, http.StatusNoContent, plain.Code)
	assert.Empty(t, plain.Header().Get("HX-Trigger"))
}

// refonte-ihm case 14
func TestAddPeer_HTMXFailureDoesNotTrigger(t *testing.T) {
	cases := map[string]url.Values{
		"invalid address": addPeerForm("no-host"),
		"missing address": {"id": {"lnd-0"}},
		"invalid id":      {"id": {"bad id"}, "uri": {"02ab@h:9735"}},
		"LND error":       addPeerForm("02ab@h:9735"),
	}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.GrpcFactory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(nil, assert.AnError)

			rr := doHTMX(h, http.MethodPost, addPeerPath, form)

			assert.Empty(t, rr.Header().Get("HX-Trigger"))
			assert.Contains(t, rr.Body.String(), "❌")
			if name != "LND error" {
				h.GrpcFactory.Lightning.AssertNotCalled(t, "ConnectPeer", mock.Anything, mock.Anything)
			}
		})
	}
}
