package integration

import (
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/require"
)

// Nothing publishes to a whole session or to everyone yet, so these audiences are published on the
// application bus (harness.Bus, the in-process bus) and observed through the real stream route.

// nats-sse case 2: a session notification reaches every tab of the session, and only them.
func TestSSE_SessionAudience(t *testing.T) {
	h := testsupport.NewTestHarness()
	srv := newSSEServer(t, h)
	first := openStream(t, srv, sidA, tab1)
	second := openStream(t, srv, sidA, tab2)
	otherBrowser := openStream(t, srv, sidB, tab1)
	settle()

	require.NoError(t, h.Bus.Publish(sse.Notification{
		Audience: sse.Audience{Kind: sse.AudienceSession, SID: sidA},
		Event:    "message",
		Data:     "for session A",
	}))

	first.expect(t, "message", "for session A")
	second.expect(t, "message", "for session A")
	assertSilent(t, first, second, otherBrowser)
}

// nats-sse case 3: an "all" notification reaches every client, on the event it names.
func TestSSE_AllAudience(t *testing.T) {
	h := testsupport.NewTestHarness()
	srv := newSSEServer(t, h)
	clients := []*sseClient{
		openStream(t, srv, sidA, tab1),
		openStream(t, srv, sidA, tab2),
		openStream(t, srv, sidB, tab1),
		openStream(t, srv, sidB, ""),
	}
	settle()

	for _, event := range []string{"message", "error"} {
		require.NoError(t, h.Bus.Publish(sse.Notification{
			Audience: sse.Audience{Kind: sse.AudienceAll},
			Event:    event,
			Data:     "everyone " + event,
		}))
	}

	for _, c := range clients {
		c.expect(t, "message", "everyone message")
		c.expect(t, "error", "everyone error")
	}
	assertSilent(t, clients...)
}
