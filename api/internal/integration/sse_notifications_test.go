package integration

import (
	"encoding/json"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// nextNotification reads the next event, which must carry a rendered notification of the level in
// a single frame.
func (c *sseClient) nextNotification(t *testing.T, event, level string) *html.Node {
	t.Helper()
	e := c.next(t)
	require.Equal(t, event, e.Name, "client %s: %q", c.name, e.Data)
	assert.NotContains(t, e.Data, "\n", "client %s: the notification fits in one frame", c.name)
	return assertNotification(t, parseHTML(t, e.Data), level)
}

// refonte-ihm case 4
func TestSSE_PaymentUpdatesAreNotifications(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, successfulPayment())
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	pay(t, srv, sidA, header(tab1))

	inFlight := origin.nextNotification(t, "message", "info")
	assert.Contains(t, textOf(inFlight), "4242")
	assert.Contains(t, textOf(inFlight), "IN_FLIGHT")
	// ui-polish (I12), case 6: only a payment outcome carries a code.
	assert.Empty(t, valueOf(inFlight, "data-code"))
	succeeded := origin.nextNotification(t, "message", "success")
	assert.Contains(t, textOf(succeeded), "4242")
	assert.Contains(t, textOf(succeeded), "SUCCEEDED")
	assert.Equal(t, "payment-succeeded", valueOf(succeeded, "data-code"))
	assertSilent(t, origin) // nothing left over, in particular no broken frame
}

// ui-polish (I11), case 14: a stream error never echoes its raw text (LND or not), whatever it
// is; markup in it can no longer reach the page either, since none of it is shown any more.
func TestSSE_PaymentStreamError_UnknownErrorIsGeneric(t *testing.T) {
	const injection = `<img src=x onerror=alert(1)>`
	h := testsupport.NewTestHarness()
	mockPayment(h, &failingPaymentStream{err: status.Error(codes.Internal, "secret internal detail "+injection)})
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	pay(t, srv, sidA, header(tab1))

	failure := origin.nextNotification(t, "error", "error")
	text := textOf(failure)
	assert.Contains(t, text, "The payment failed.")
	assert.NotContains(t, text, "secret internal detail")
	assert.NotContains(t, text, injection)
	assert.Empty(t, elementsWhere(parseHTML(t, text), withTag("img")))
}

// ui-polish (I11), case 13: a mapped LND error becomes a plain, specific message; the gRPC
// plumbing never leaks through it.
func TestSSE_PaymentStreamError_InvoiceExpired(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, &failingPaymentStream{err: status.Error(codes.Unknown, "invoice expired. Valid until 2026-11-28 21:03:37 +0000 UTC")})
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	pay(t, srv, sidA, header(tab1))

	failure := origin.nextNotification(t, "error", "error")
	text := textOf(failure)
	assert.Contains(t, text, "expired")
	for _, mustNot := range []string{"rpc error", "code =", "desc ="} {
		assert.NotContains(t, text, mustNot)
	}
}

// ui-polish (I11), case 15: a FAILED payment explains itself from its failure reason, and still
// carries the payment-failed code like a stream error.
func TestSSE_FailedPaymentMentionsTheReason(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPayment(h, &testsupport.PaymentStream{Payments: []*lnrpc.Payment{
		{ValueSat: 4242, Status: lnrpc.Payment_FAILED, FailureReason: lnrpc.PaymentFailureReason_FAILURE_REASON_INSUFFICIENT_BALANCE},
	}})
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	pay(t, srv, sidA, header(tab1))

	failed := origin.nextNotification(t, "message", "error")
	assert.Contains(t, textOf(failed), "balance")
	assert.Equal(t, "payment-failed", valueOf(failed, "data-code"))
}

// refonte-ihm case 7: a notification without a level (or with an unknown one) is an information,
// whatever its event.
func TestSSE_NotificationWithoutKnownLevelIsInfo(t *testing.T) {
	h := testsupport.NewTestHarness()
	srv := newSSEServer(t, h)
	client := openStream(t, srv, sidA, tab1)
	settle()

	for _, event := range []string{"message", "error"} {
		require.NoError(t, h.Bus.Publish(sse.Notification{
			Audience: sse.Audience{Kind: sse.AudienceAll},
			Event:    event,
			Data:     "no level on " + event,
		}))

		n := client.nextNotification(t, event, "info")
		assert.Contains(t, textOf(n), "no level on "+event)
	}

	// decoded from the wire format, as a notification published by another version of the api
	var unknown sse.Notification
	require.NoError(t, json.Unmarshal([]byte(`{"audience":{"kind":"all"},"event":"message","data":"odd level","level":"critical"}`), &unknown))
	require.NoError(t, h.Bus.Publish(unknown))

	n := client.nextNotification(t, "message", "info")
	assert.Contains(t, textOf(n), "odd level")
}
