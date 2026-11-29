package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	config "github.com/Lmare/lightning-playground"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin follow-up of slice 1a: an open event stream ends soon after its session is revoked
// or expires.

// sessionCheck is how often the harness makes an open stream check its session.
const sessionCheck = 20 * time.Millisecond

// revocationServer serves an application whose streams check their session often. Its client holds
// no cookie: each stream brings its own session.
func revocationServer(t *testing.T) (*testsupport.TestHarness, *httptest.Server) {
	t.Helper()
	h := testsupport.NewTestHarness(testsupport.WithConfig(func(c *config.Config) {
		c.StreamSessionCheckInterval = sessionCheck
	}))
	srv := httptest.NewServer(h.Router)
	t.Cleanup(srv.Close) // runs after the cleanups that disconnect the streams
	return h, srv
}

// assertEnded checks that the server ends the stream within a bounded delay.
func (c *sseClient) assertEnded(t *testing.T, msg string) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(eventTimeout):
		assert.Fail(t, "the stream is still open", "client %s: %s", c.name, msg)
	}
}

// assertStillOpen lets several checks happen, then expects a broadcast to reach every client.
func assertStillOpen(t *testing.T, h *testsupport.TestHarness, clients ...*sseClient) {
	t.Helper()
	time.Sleep(quietPeriod)
	require.NoError(t, h.Bus.Publish(sse.Notification{
		Audience: sse.Audience{Kind: sse.AudienceAll},
		Event:    "message",
		Data:     "still there",
	}))
	for _, c := range clients {
		select {
		case <-c.done:
			assert.Fail(t, "the stream of a valid session ended", "client %s", c.name)
		default:
			c.expect(t, "message", "still there")
		}
	}
}

func TestStreamRevocation_LogoutEndsOnlyThatSessionsStreams(t *testing.T) {
	h, srv := revocationServer(t)
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	leaving := loginCookie(t, h, "alice", userPassword)
	staying := loginCookie(t, h, "alice", userPassword)
	first := openSessionStream(t, srv, leaving, sidA, tab1)
	second := openSessionStream(t, srv, leaving, sidA, tab2)
	other := openSessionStream(t, srv, staying, sidB, tab1)
	assertStillOpen(t, h, first, second, other)

	require.Less(t, send(h, http.MethodPost, logoutPath, url.Values{}, withCookies(leaving)).Code, http.StatusBadRequest)

	first.assertEnded(t, "logged out")
	second.assertEnded(t, "logged out, other tab")
	assertStillOpen(t, h, other)
}

func TestStreamRevocation_PasswordChangeEndsTheOldSessionsStreams(t *testing.T) {
	h, srv := revocationServer(t)
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	current := loginCookie(t, h, "alice", userPassword)
	elsewhere := loginCookie(t, h, "alice", userPassword)
	changing := openSessionStream(t, srv, current, sidA, tab1)
	away := openSessionStream(t, srv, elsewhere, sidB, tab1)
	admin := openSessionStream(t, srv, h.AdminCookie(), sidB, tab2)

	rr := send(h, http.MethodPost, passwordPath, passwordForm(userPassword, newPassword, newPassword), withCookies(current))
	assertAccepted(t, rr, "password change")
	fresh := cookieNamed(rr, authCookie)
	require.NotNil(t, fresh)

	changing.assertEnded(t, "session replaced")
	away.assertEnded(t, "session revoked")
	assertStillOpen(t, h, admin, openSessionStream(t, srv, fresh, sidA, tab2))
}

// The other api replica only shares the session store: the revocation must be seen from there.
func TestStreamRevocation_SessionDeletedByAnotherInstance(t *testing.T) {
	h, srv := revocationServer(t)
	alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	stream := openSessionStream(t, srv, loginCookie(t, h, "alice", userPassword), sidA, tab1)
	admin := openSessionStream(t, srv, h.AdminCookie(), sidB, tab1)

	require.NoError(t, h.SessionRepo.DeleteForAccount(context.Background(), alice.ID))

	stream.assertEnded(t, "session deleted from the store")
	assertStillOpen(t, h, admin)
}

func TestStreamRevocation_IdleExpiry(t *testing.T) {
	h, srv := revocationServer(t)
	stream := openSessionStream(t, srv, h.LoginAs(accountdomain.RoleUser, "lnd-1"), sidA, tab1)
	assertStillOpen(t, h, stream)

	h.Clock.Advance(12*time.Hour + time.Minute)

	stream.assertEnded(t, "idle for more than 12 hours")
}

// An open stream is not activity: it must not keep an otherwise unused session alive.
func TestStreamRevocation_AnOpenStreamDoesNotExtendTheSession(t *testing.T) {
	h, srv := revocationServer(t)
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")
	stream := openSessionStream(t, srv, cookie, sidA, tab1)

	h.Clock.Advance(7 * time.Hour)
	assertStillOpen(t, h, stream)
	h.Clock.Advance(6 * time.Hour) // 13 hours without any request

	stream.assertEnded(t, "no request for 13 hours")
	assertSignedOut(t, h, cookie, "no request for 13 hours")
}

func TestStreamRevocation_AbsoluteExpiry(t *testing.T) {
	h, srv := revocationServer(t)
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")
	stream := openSessionStream(t, srv, cookie, sidA, tab1)

	// 15 visits, 11 hours apart: 165 hours, never idle for 12
	for visit := 1; visit <= 15; visit++ {
		h.Clock.Advance(11 * time.Hour)
		require.Equal(t, http.StatusOK, sessionStatus(h, cookie), "visit %d", visit)
	}
	assertStillOpen(t, h, stream)
	h.Clock.Advance(4 * time.Hour) // 169 hours: past 7 days, only 4 hours idle

	stream.assertEnded(t, "older than 7 days")
}
