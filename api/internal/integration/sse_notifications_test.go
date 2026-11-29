package integration

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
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
	succeeded := origin.nextNotification(t, "message", "success")
	assert.Contains(t, textOf(succeeded), "4242")
	assert.Contains(t, textOf(succeeded), "SUCCEEDED")
	assertSilent(t, origin) // nothing left over, in particular no broken frame
}

// refonte-ihm case 6: the error text comes from LND, it must never reach the page as markup.
func TestSSE_PaymentStreamErrorIsEscaped(t *testing.T) {
	const injection = `<img src=x onerror=alert(1)>`
	h := testsupport.NewTestHarness()
	mockPayment(h, &failingPaymentStream{err: errors.New("boom " + injection)})
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	pay(t, srv, sidA, header(tab1))

	e := origin.next(t)
	require.Equal(t, "error", e.Name, "%q", e.Data)
	assert.NotContains(t, e.Data, "<img")
	doc := parseHTML(t, e.Data)
	assert.Empty(t, elementsWhere(doc, withTag("img")))
	n := assertNotification(t, doc, "error")
	assert.Contains(t, textOf(n), injection, "the text is shown as it is")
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
