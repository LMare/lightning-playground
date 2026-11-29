package integration

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

const (
	sidA = "0123456789abcdef0123456789abcdef"
	sidB = "fedcba9876543210fedcba9876543210"
	tab1 = "11111111111111111111111111111111"
	tab2 = "22222222222222222222222222222222"
)

const (
	eventTimeout = 2 * time.Second
	quietPeriod  = 300 * time.Millisecond
)

type sseEvent struct{ Name, Data string }

// sseClient is a browser-like client of the SSE stream.
type sseClient struct {
	name   string
	events chan sseEvent
	done   chan struct{} // closed once the stream is over
}

// newSSEServer serves the application router on a real listener, needed to read a live stream.
// Its client is signed in as the admin.
func newSSEServer(t *testing.T, h *testsupport.TestHarness) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h.Router)
	t.Cleanup(srv.Close) // runs after the cleanups that disconnect the streams

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	base, err := url.Parse(srv.URL)
	require.NoError(t, err)
	admin := h.AdminCookie()
	jar.SetCookies(base, []*http.Cookie{{Name: admin.Name, Value: admin.Value, Path: "/"}})
	srv.Client().Jar = jar
	return srv
}

// openStream connects a client for (sid, tab); an empty tab omits the query parameter.
// It returns once the init frame is received.
func openStream(t *testing.T, srv *httptest.Server, sid, tab string) *sseClient {
	t.Helper()
	return connectStream(t, srv, sid, tab)
}

// openSessionStream connects a client for (sid, tab) signed in with the session cookie auth; the
// server client must not hold a session of its own.
func openSessionStream(t *testing.T, srv *httptest.Server, auth *http.Cookie, sid, tab string) *sseClient {
	t.Helper()
	return connectStream(t, srv, sid, tab, auth)
}

func connectStream(t *testing.T, srv *httptest.Server, sid, tab string, cookies ...*http.Cookie) *sseClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)

	target := srv.URL + "/api/v1/stream-event"
	if tab != "" {
		target += "?tab=" + url.QueryEscape(tab)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sid})
	for _, c := range cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	c := &sseClient{name: "(sid=" + sid[:4] + ", tab=" + tab + ")", events: make(chan sseEvent, 64), done: make(chan struct{})}
	go func() {
		readEvents(resp.Body, c.events)
		close(c.done)
	}()

	require.Equal(t, "init", c.next(t).Name, "the stream starts with the init frame")
	return c
}

// readEvents parses an SSE stream; comments (keep-alive pings) are ignored.
func readEvents(body io.Reader, out chan<- sseEvent) {
	scanner := bufio.NewScanner(body)
	name := ""
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case line == "":
			if data != nil {
				if name == "" {
					name = "message" // SSE default
				}
				out <- sseEvent{Name: name, Data: strings.Join(data, "\n")}
			}
			name, data = "", nil
		case field == "event":
			name = value
		case field == "data":
			data = append(data, value)
		case field == "id" || field == "retry":
		case field != "":
			// a line that is neither a field of the protocol nor a comment breaks the framing
			out <- sseEvent{Name: "unframed", Data: line}
		}
	}
}

// settle leaves the server the time to register the streams that were just opened.
func settle() { time.Sleep(100 * time.Millisecond) }

func (c *sseClient) next(t *testing.T) sseEvent {
	t.Helper()
	select {
	case e := <-c.events:
		return e
	case <-time.After(eventTimeout):
		require.FailNow(t, "no event received", "client %s", c.name)
		return sseEvent{}
	}
}

// expect reads the next event and checks its name and the values it carries.
func (c *sseClient) expect(t *testing.T, name string, values ...string) {
	t.Helper()
	e := c.next(t)
	assert.Equal(t, name, e.Name, "client %s: %q", c.name, e.Data)
	for _, v := range values {
		assert.Contains(t, e.Data, v, "client %s", c.name)
	}
}

// assertSilent checks that none of the clients receives anything during the quiet period.
func assertSilent(t *testing.T, clients ...*sseClient) {
	t.Helper()
	time.Sleep(quietPeriod)
	for _, c := range clients {
		select {
		case e := <-c.events:
			assert.Fail(t, "unexpected event", "client %s received %q on %q", c.name, e.Data, e.Name)
		default:
		}
	}
}

// failingPaymentStream yields the payments then fails with err.
type failingPaymentStream struct {
	grpc.ServerStreamingClient[lnrpc.Payment]
	payments []*lnrpc.Payment
	err      error
}

func (s *failingPaymentStream) Recv() (*lnrpc.Payment, error) {
	if len(s.payments) == 0 {
		return nil, s.err
	}
	p := s.payments[0]
	s.payments = s.payments[1:]
	return p, nil
}

// mockPayment makes the next payment answer with the stream.
func mockPayment(h *testsupport.TestHarness, stream grpc.ServerStreamingClient[lnrpc.Payment]) {
	h.GrpcFactory.Router.On("EstimateRouteFee", mock.Anything, mock.Anything).Return(nil, assert.AnError)
	h.GrpcFactory.Router.On("SendPaymentV2", mock.Anything, mock.Anything).Return(stream, nil).Once()
}

func successfulPayment() *testsupport.PaymentStream {
	return &testsupport.PaymentStream{Payments: []*lnrpc.Payment{
		{ValueSat: 4242, Status: lnrpc.Payment_IN_FLIGHT},
		{ValueSat: 4242, Status: lnrpc.Payment_SUCCEEDED},
	}}
}

// pay starts a payment; an empty sid sends no cookie and a nil tabHeader no X-Tab-ID.
func pay(t *testing.T, srv *httptest.Server, sid string, tabHeader *string) {
	t.Helper()
	form := url.Values{"id": {"lnd-0"}, "paymentRequest": {"lnbc1"}}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/lightning/payment", strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sid})
	}
	if tabHeader != nil {
		req.Header.Set("X-Tab-ID", *tabHeader)
	}

	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func header(v string) *string { return &v }

// nats-sse case 1: the updates reach the tab that started the payment, and only that one.
func TestSSE_PaymentReachesOnlyTheTabThatStartedIt(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, successfulPayment())
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	otherTab := openStream(t, srv, sidA, tab2)
	otherBrowser := openStream(t, srv, sidB, tab1) // knowing the tab id is not enough
	noTab := openStream(t, srv, sidA, "")
	settle()

	pay(t, srv, sidA, header(tab1))

	origin.expect(t, "message", "4242", "IN_FLIGHT")
	origin.expect(t, "message", "4242", "SUCCEEDED")
	assertSilent(t, origin, otherTab, otherBrowser, noTab)
}

// nats-sse cases 4 and 5 end to end: the ids handed out with the page route the notifications.
func TestSSE_IDsOfTheRenderedPageRouteThePayment(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, successfulPayment())
	srv := newSSEServer(t, h)

	first := doPlain(h, http.MethodGet, "/node", nil)
	cookies := sessionCookies(first)
	require.Len(t, cookies, 1)
	sid := cookies[0].Value
	firstTab, _ := tabIDsOf(t, first.Body.String())
	secondTab, _ := tabIDsOf(t, getWithCookie(h, "/node", sessionCookie+"="+sid).Body.String())

	origin := openStream(t, srv, sid, firstTab)
	other := openStream(t, srv, sid, secondTab)
	settle()

	pay(t, srv, sid, header(firstTab))

	origin.expect(t, "message", "IN_FLIGHT")
	origin.expect(t, "message", "SUCCEEDED")
	assertSilent(t, other)
}

// nats-sse case 6: without a valid X-Tab-ID the whole session is notified, and only it.
func TestSSE_PaymentWithoutValidTabIDFallsBackToTheSession(t *testing.T) {
	headers := map[string]*string{
		"missing":   nil,
		"empty":     header(""),
		"garbage":   header("nope"),
		"31 chars":  header(strings.Repeat("a", 31)),
		"33 chars":  header(strings.Repeat("a", 33)),
		"uppercase": header(strings.Repeat("A", 32)),
		"subject":   header(tab1 + ".x"),
		"wildcard":  header(">"),
	}
	for name, tabHeader := range headers {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			mockPayment(h, successfulPayment())
			srv := newSSEServer(t, h)
			session := []*sseClient{
				openStream(t, srv, sidA, tab1),
				openStream(t, srv, sidA, tab2),
				openStream(t, srv, sidA, ""),      // stream without tab id
				openStream(t, srv, sidA, "bogus"), // stream with an invalid tab id
			}
			otherBrowser := openStream(t, srv, sidB, tab1)
			settle()

			pay(t, srv, sidA, tabHeader)

			for _, c := range session {
				c.expect(t, "message", "4242", "IN_FLIGHT")
				c.expect(t, "message", "4242", "SUCCEEDED")
			}
			assertSilent(t, append(session, otherBrowser)...)
		})
	}
}

// A payment sent without session cookie belongs to a brand new session: nobody else is notified.
func TestSSE_PaymentWithoutSessionIsNotBroadcast(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, successfulPayment())
	srv := newSSEServer(t, h)
	a := openStream(t, srv, sidA, tab1)
	b := openStream(t, srv, sidB, tab2)
	settle()

	pay(t, srv, "", header(tab1))

	assertSilent(t, a, b)
}

// nats-sse case 7: the stream error is sent on the "error" event to the same audience, and a
// multi-line raw error still fits the generic message in one frame (ui-polish/I11: the raw text
// itself is never shown, only logged).
func TestSSE_PaymentStreamError(t *testing.T) {
	newStream := func() *failingPaymentStream {
		return &failingPaymentStream{
			payments: []*lnrpc.Payment{{ValueSat: 4242, Status: lnrpc.Payment_IN_FLIGHT}},
			err:      errors.New("boom\nbang"),
		}
	}

	t.Run("tab audience", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		mockPayment(h, newStream())
		srv := newSSEServer(t, h)
		origin := openStream(t, srv, sidA, tab1)
		otherTab := openStream(t, srv, sidA, tab2)
		otherBrowser := openStream(t, srv, sidB, tab1)
		settle()

		pay(t, srv, sidA, header(tab1))

		origin.expect(t, "message", "4242", "IN_FLIGHT")
		failure := origin.nextNotification(t, "error", "error")
		assert.Contains(t, textOf(failure), "The payment failed.")
		assert.Equal(t, "payment-failed", valueOf(failure, "data-code"))
		assertSilent(t, origin, otherTab, otherBrowser)
	})

	t.Run("session audience", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		mockPayment(h, newStream())
		srv := newSSEServer(t, h)
		first := openStream(t, srv, sidA, tab1)
		second := openStream(t, srv, sidA, tab2)
		otherBrowser := openStream(t, srv, sidB, tab1)
		settle()

		pay(t, srv, sidA, nil)

		for _, c := range []*sseClient{first, second} {
			c.expect(t, "message", "4242", "IN_FLIGHT")
			failure := c.nextNotification(t, "error", "error")
			assert.Contains(t, textOf(failure), "The payment failed.")
			assert.Equal(t, "payment-failed", valueOf(failure, "data-code"))
		}
		assertSilent(t, first, second, otherBrowser)
	})
}
