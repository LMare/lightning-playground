package sse_test

import (
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/stretchr/testify/assert"
)

// wallet-unlock-ux: IsToast tells the stream handler whether to render a notification or write the
// data as escaped plain text (node-state carries only a node id, not a message to show as a toast).
func TestNotification_IsToast(t *testing.T) {
	cases := map[string]bool{
		"message":    true,
		"error":      true,
		"node-state": false,
		"":           false,
		"other":      false,
	}
	for event, want := range cases {
		n := sse.Notification{Event: event}
		assert.Equal(t, want, n.IsToast(), event)
	}
}

func TestEventNodeState_Value(t *testing.T) {
	assert.Equal(t, "node-state", sse.EventNodeState)
}
