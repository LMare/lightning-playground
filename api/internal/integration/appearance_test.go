package integration

import (
	"net/http"
	"net/url"
	"testing"

	peersrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/peersrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const aliasPath = "/api/v1/lightning/alias"

// lnd-officiel case 4: LND refuses an announcement update that changes nothing, yet
// saving the form again with the current values stays a success.
func TestAlias_UnchangedValuesAreASuccess(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.GrpcFactory.Peers.On("UpdateNodeAnnouncement", mock.Anything, mock.Anything).
		Return(nil, status.Error(codes.Unknown, "unable to detect any new values to update the node announcement"))
	form := url.Values{"id": {"lnd-0"}, "alias": {"bob"}, "color": {"#000000"}}

	plain := doPlain(h, http.MethodPut, aliasPath, form)
	assert.Equal(t, http.StatusNoContent, plain.Code)

	htmx := doHTMX(h, http.MethodPut, aliasPath, form)
	assert.Contains(t, htmx.Header().Get("HX-Trigger"), "alias-updated")
	assert.Contains(t, htmx.Body.String(), "✅")

	h.GrpcFactory.Peers.AssertExpectations(t)
}

// lnd-officiel case 5: a rejected request never reaches LND.
func TestAlias_InvalidRequestNeverReachesLnd(t *testing.T) {
	cases := map[string]url.Values{
		"invalid id":    {"id": {"bad id"}, "alias": {"bob"}, "color": {"#000000"}},
		"missing alias": {"id": {"lnd-0"}, "color": {"#000000"}},
		"missing color": {"id": {"lnd-0"}, "alias": {"bob"}},
	}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.GrpcFactory.Peers.On("UpdateNodeAnnouncement", mock.Anything, mock.Anything).
				Return(&peersrpc.NodeAnnouncementUpdateResponse{}, nil).Maybe()

			plain := doPlain(h, http.MethodPut, aliasPath, form)
			assert.Equal(t, http.StatusBadRequest, plain.Code)

			htmx := doHTMX(h, http.MethodPut, aliasPath, form)
			assert.Contains(t, htmx.Body.String(), "❌")
			assert.Empty(t, htmx.Header().Get("HX-Trigger"))

			h.GrpcFactory.Peers.AssertNotCalled(t, "UpdateNodeAnnouncement", mock.Anything, mock.Anything)
		})
	}
}
