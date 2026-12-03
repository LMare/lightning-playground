package integration

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// users-admin 1c: when the credential cannot be forgotten, the assignment stands: the admin gets the
// success answer, the failure is logged, and the user is refused their former node.
func TestMacaroon_AssignmentStandsWhenTheCredentialCannotBeForgotten(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			f := newRevocationFixture(t, bakeryBehaviour{})
			f.h.Macaroons.FailDelete(errors.New("credential database down"))

			var rr *httptest.ResponseRecorder
			output := captureOutput(t, func() {
				rr = send(f.h, http.MethodPut, assignPath, assignForm(f.alice.ID, ""), append(options, withCookies(f.h.AdminCookie()))...)
			})

			assertAccepted(t, rr, "assignment")
			if kind == "htmx" {
				assertToast(t, rr, "success")
			}
			assert.Empty(t, requireAccount(t, f.h, "alice").NodeID, "the assignment is saved")
			assert.Contains(t, output, "[ERROR]")
			assert.Contains(t, output, "credential database down", "the cause is logged")

			opened := len(openedConnections(f.h))
			forbidden := send(f.h, http.MethodGet, nodeInfoPath+"?id=lnd-1", nil, withCookies(f.cookie))
			assert.Equal(t, http.StatusForbidden, forbidden.Code)
			assert.Len(t, openedConnections(f.h), opened, "no node is reached")
		})
	}
}
