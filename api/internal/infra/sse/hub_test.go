package sse_test

import (
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sid  = "0123456789abcdef0123456789abcdef"
	tab1 = "11111111111111111111111111111111"
	tab2 = "22222222222222222222222222222222"
)

func toAll(data string) sse.Notification {
	return sse.Notification{Audience: sse.Audience{Kind: sse.AudienceAll}, Event: "message", Data: data}
}

// assertNothingPending checks that no notification waits in the channel (a closed channel is fine).
func assertNothingPending(t *testing.T, ch <-chan sse.Notification) {
	t.Helper()
	select {
	case n, open := <-ch:
		if open {
			assert.Fail(t, "unexpected notification", "%+v", n)
		}
	case <-time.After(50 * time.Millisecond):
	}
}

func assertReceives(t *testing.T, ch <-chan sse.Notification, want sse.Notification) {
	t.Helper()
	select {
	case got, open := <-ch:
		require.True(t, open, "client channel closed")
		assert.Equal(t, want, got)
	case <-time.After(time.Second):
		require.FailNow(t, "notification not received", "%+v", want)
	}
}

// nats-sse case 9: a client that does not read never blocks Deliver nor starves the others.
func TestHub_SlowClientDoesNotBlockDelivery(t *testing.T) {
	hub := sse.NewHub()
	slow, unregisterSlow := hub.Register(sid, tab1)
	defer unregisterSlow()
	fast, unregisterFast := hub.Register(sid, tab2)
	defer unregisterFast()

	received := make(chan int, 1)
	go func() {
		count := 0
		for i := 0; i < 1000; i++ {
			hub.Deliver(toAll("n"))
			select {
			case <-fast:
				count++
			case <-time.After(time.Second):
				received <- count
				return
			}
		}
		received <- count
	}()

	select {
	case count := <-received:
		assert.Equal(t, 1000, count, "the reading client receives every notification")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Deliver is blocked by the slow client")
	}
	assert.Positive(t, len(slow), "the slow client keeps the notifications that fit in its buffer")
}

// nats-sse case 9: disconnect removes the client.
func TestHub_UnregisterRemovesTheClient(t *testing.T) {
	hub := sse.NewHub()
	gone, unregisterGone := hub.Register(sid, tab1)
	stays, unregisterStays := hub.Register(sid, tab2)
	defer unregisterStays()
	hub.Deliver(toAll("before"))
	assertReceives(t, gone, toAll("before"))
	assertReceives(t, stays, toAll("before"))

	unregisterGone()
	hub.Deliver(toAll("after"))

	assertReceives(t, stays, toAll("after"))
	assertNothingPending(t, gone)
}

// A reconnecting tab may be registered twice for a moment: closing the old stream keeps the new one.
func TestHub_UnregisterKeepsTheOtherConnectionOfTheSameTab(t *testing.T) {
	hub := sse.NewHub()
	_, unregisterOld := hub.Register(sid, tab1)
	current, unregisterCurrent := hub.Register(sid, tab1)
	defer unregisterCurrent()

	unregisterOld()
	n := sse.Notification{Audience: sse.Audience{Kind: sse.AudienceTab, SID: sid, Tab: tab1}, Event: "message", Data: "still here"}
	hub.Deliver(n)

	assertReceives(t, current, n)
}

// A notification without a known audience must not turn into a broadcast.
func TestHub_UnknownAudienceReachesNobody(t *testing.T) {
	hub := sse.NewHub()
	client, unregister := hub.Register(sid, tab1)
	defer unregister()

	hub.Deliver(sse.Notification{Event: "message", Data: "no audience"})
	hub.Deliver(sse.Notification{Audience: sse.Audience{Kind: "everyone", SID: sid, Tab: tab1}, Event: "message", Data: "bad kind"})

	assertNothingPending(t, client)
}

// Meaningful with -race (nats-sse case 10): clients come and go while notifications are delivered.
func TestHub_ConcurrentDeliverAndDisconnect(t *testing.T) {
	hub := sse.NewHub()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				hub.Deliver(toAll("n"))
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, unregister := hub.Register(sid, tab1)
				unregister()
			}
		}()
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "deadlock between Deliver and Register/unregister")
	}
}
