package sse_test

import (
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wallet-unlock-ux case 23: StateChanged reaches every client, carries only the node id, and is
// not a toast.
func TestNodeNotifier_StateChangedReachesEveryClient(t *testing.T) {
	bus := recordingBus{sent: make(chan sse.Notification, 4)}

	sse.NewNodeNotifier(bus).StateChanged("lnd-0")

	select {
	case n := <-bus.sent:
		assert.Equal(t, sse.Audience{Kind: sse.AudienceAll}, n.Audience)
		assert.Equal(t, sse.EventNodeState, n.Event)
		assert.Equal(t, "lnd-0", n.Data)
		assert.False(t, n.IsToast())
	case <-time.After(time.Second):
		require.FailNow(t, "StateChanged did not publish")
	}
}

// wallet-unlock-ux case 23: Ready/NotReady target the initiator (its tab, or its whole session
// without a tab id), with the matching level, and are toasts naming the node.
func TestNodeNotifier_ReadyAndNotReady(t *testing.T) {
	cases := []struct {
		name         string
		tab          string
		call         func(n *sse.NodeNotifier, r domain.Recipient)
		wantEvent    string
		wantLevel    sse.Level
		wantAudience sse.Audience
	}{
		{"ready, tab recipient", tab1, func(n *sse.NodeNotifier, r domain.Recipient) { n.Ready(r, "lnd-0") },
			"message", sse.LevelSuccess, sse.Audience{Kind: sse.AudienceTab, SID: sid, Tab: tab1}},
		{"ready, session recipient", "", func(n *sse.NodeNotifier, r domain.Recipient) { n.Ready(r, "lnd-0") },
			"message", sse.LevelSuccess, sse.Audience{Kind: sse.AudienceSession, SID: sid}},
		{"not ready, tab recipient", tab1, func(n *sse.NodeNotifier, r domain.Recipient) { n.NotReady(r, "lnd-0") },
			"error", sse.LevelError, sse.Audience{Kind: sse.AudienceTab, SID: sid, Tab: tab1}},
		{"not ready, session recipient", "", func(n *sse.NodeNotifier, r domain.Recipient) { n.NotReady(r, "lnd-0") },
			"error", sse.LevelError, sse.Audience{Kind: sse.AudienceSession, SID: sid}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recipient, err := domain.NewRecipient(sid, c.tab)
			require.NoError(t, err)
			bus := recordingBus{sent: make(chan sse.Notification, 1)}

			c.call(sse.NewNodeNotifier(bus), recipient)

			select {
			case n := <-bus.sent:
				assert.Equal(t, c.wantAudience, n.Audience)
				assert.Equal(t, c.wantEvent, n.Event)
				assert.Equal(t, c.wantLevel, n.Level)
				assert.Contains(t, n.Data, "lnd-0")
				assert.True(t, n.IsToast())
			case <-time.After(time.Second):
				require.FailNow(t, "no notification published", c.name)
			}
		})
	}
}
