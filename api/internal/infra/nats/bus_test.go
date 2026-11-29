package nats_test

import (
	"encoding/json"
	"testing"
	"time"

	natsbus "github.com/Lmare/lightning-playground/api/internal/infra/nats"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sidA = "0123456789abcdef0123456789abcdef"
	sidB = "fedcba9876543210fedcba9876543210"
	tab1 = "11111111111111111111111111111111"
	tab2 = "22222222222222222222222222222222"
)

var _ sse.Bus = (*natsbus.Bus)(nil)

// startServer runs an embedded nats-server on a random port.
func startServer(t *testing.T) *server.Server {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: server.RANDOM_PORT, NoLog: true, NoSigs: true})
	require.NoError(t, err)
	go srv.Start()
	t.Cleanup(func() {
		srv.Shutdown()
		srv.WaitForShutdown()
	})
	require.True(t, srv.ReadyForConnections(5*time.Second), "embedded nats-server not ready")
	return srv
}

// newPod is the notification pipeline of one api replica.
func newPod(t *testing.T, url string) (*sse.Hub, *natsbus.Bus) {
	t.Helper()
	hub := sse.NewHub()
	bus, err := natsbus.Connect(url, hub)
	require.NoError(t, err)
	t.Cleanup(func() { bus.Close() })
	return hub, bus
}

// settle leaves the server the time to register the subscriptions.
func settle() { time.Sleep(200 * time.Millisecond) }

type client struct {
	name string
	ch   <-chan sse.Notification
}

func register(t *testing.T, hub *sse.Hub, name, sid, tab string) client {
	t.Helper()
	ch, unregister := hub.Register(sid, tab)
	t.Cleanup(unregister)
	return client{name: name, ch: ch}
}

func assertReceives(t *testing.T, c client, want sse.Notification) {
	t.Helper()
	select {
	case got := <-c.ch:
		assert.Equal(t, want, got, c.name)
	case <-time.After(2 * time.Second):
		assert.Fail(t, "notification not received", "%s: %+v", c.name, want)
	}
}

func assertSilent(t *testing.T, clients ...client) {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	for _, c := range clients {
		select {
		case n := <-c.ch:
			assert.Fail(t, "unexpected notification", "%s: %+v", c.name, n)
		default:
		}
	}
}

func audiences() map[string]sse.Audience {
	return map[string]sse.Audience{
		"all":     {Kind: sse.AudienceAll},
		"session": {Kind: sse.AudienceSession, SID: sidA},
		"tab":     {Kind: sse.AudienceTab, SID: sidA, Tab: tab1},
	}
}

// nats-sse case 8: what one pod publishes reaches the matching clients of every pod, once.
func TestBus_RoundTripBetweenTwoPods(t *testing.T) {
	url := startServer(t).ClientURL()
	hubA, busA := newPod(t, url)
	hubB, _ := newPod(t, url)
	local := register(t, hubA, "pod A (A,1)", sidA, tab1)
	remote := register(t, hubB, "pod B (A,1)", sidA, tab1)
	otherTab := register(t, hubB, "pod B (A,2)", sidA, tab2)
	otherBrowser := register(t, hubB, "pod B (B,1)", sidB, tab1)
	everyone := []client{local, remote, otherTab, otherBrowser}
	reached := map[string][]client{
		"all":     everyone,
		"session": {local, remote, otherTab},
		"tab":     {local, remote},
	}
	settle()

	for name, audience := range audiences() {
		t.Run(name, func(t *testing.T) {
			sent := sse.Notification{Audience: audience, Event: "error", Data: "payload " + name + " é 💸", Level: sse.LevelError}

			require.NoError(t, busA.Publish(sent))

			for _, c := range reached[name] {
				assertReceives(t, c, sent)
			}
			assertSilent(t, everyone...)
		})
	}
}

// nats-sse section 4: the subjects of the three audiences, and a JSON wire format.
func TestBus_Subjects(t *testing.T) {
	url := startServer(t).ClientURL()
	_, bus := newPod(t, url)
	spy, err := natsgo.Connect(url)
	require.NoError(t, err)
	defer spy.Close()
	sub, err := spy.SubscribeSync("lp.notify.>")
	require.NoError(t, err)
	require.NoError(t, spy.Flush())
	subjects := map[string]string{
		"all":     "lp.notify.all",
		"session": "lp.notify.session." + sidA,
		"tab":     "lp.notify.tab." + sidA + "." + tab1,
	}

	for name, audience := range audiences() {
		require.NoError(t, bus.Publish(sse.Notification{Audience: audience, Event: "message", Data: name}))

		msg, err := sub.NextMsg(2 * time.Second)
		require.NoError(t, err, name)
		assert.Equal(t, subjects[name], msg.Subject)
		assert.True(t, json.Valid(msg.Data), "%s: JSON wire format, got %q", name, msg.Data)
	}
}

// A message that is not a notification is ignored and does not stop the subscription.
func TestBus_IgnoresInvalidPayloads(t *testing.T) {
	url := startServer(t).ClientURL()
	hub, bus := newPod(t, url)
	c := register(t, hub, "(A,1)", sidA, tab1)
	intruder, err := natsgo.Connect(url)
	require.NoError(t, err)
	defer intruder.Close()
	settle()

	for _, payload := range []string{"not json", "{}", "null"} {
		require.NoError(t, intruder.Publish("lp.notify.all", []byte(payload)))
	}
	require.NoError(t, intruder.Flush())
	assertSilent(t, c)

	sent := sse.Notification{Audience: sse.Audience{Kind: sse.AudienceAll}, Event: "message", Data: "valid"}
	require.NoError(t, bus.Publish(sent))
	assertReceives(t, c, sent)
}

// ui-polish (I12), acceptance case 8: a notification's Code survives publish and deliver across
// pods; a notification without a code (e.g. published by an older replica) still works.
func TestBus_CodeRoundTrip(t *testing.T) {
	url := startServer(t).ClientURL()
	_, busA := newPod(t, url)
	hubB, _ := newPod(t, url)
	c := register(t, hubB, "pod B", sidA, tab1)
	settle()

	withCode := sse.Notification{Audience: sse.Audience{Kind: sse.AudienceAll}, Event: "message", Data: "paid", Level: sse.LevelSuccess, Code: sse.CodePaymentSucceeded}
	require.NoError(t, busA.Publish(withCode))
	assertReceives(t, c, withCode)

	withoutCode := sse.Notification{Audience: sse.Audience{Kind: sse.AudienceAll}, Event: "message", Data: "plain"}
	require.NoError(t, busA.Publish(withoutCode))
	assertReceives(t, c, withoutCode)
}

// auto-mining case 1: a miner.NATSAnnouncer announces a mined block on lp.notify.all, in the
// api's own notification wire format (event "message", level "info", code "block-mined"), and
// every client of every api pod receives it. This guards against the sidecar's copy of the wire
// format drifting from the api's own sse.Notification: the message is decoded by the real
// Bus.Connect subscription, like any other notification.
func TestBus_MinerAnnouncementReachesEveryPod(t *testing.T) {
	url := startServer(t).ClientURL()
	hubA, _ := newPod(t, url)
	hubB, _ := newPod(t, url)
	podA := register(t, hubA, "pod A", sidA, tab1)
	podB := register(t, hubB, "pod B", sidB, tab1)
	settle()

	ann, err := miner.NewNATSAnnouncer(url)
	require.NoError(t, err)

	require.NoError(t, ann.Announce(miner.Block{Height: 42, Hash: "00000000deadbeef"}))

	for _, c := range []client{podA, podB} {
		select {
		case got := <-c.ch:
			assert.Equal(t, sse.Audience{Kind: sse.AudienceAll}, got.Audience, c.name)
			assert.Equal(t, "message", got.Event, c.name)
			assert.Equal(t, sse.LevelInfo, got.Level, c.name)
			assert.Equal(t, sse.Code("block-mined"), got.Code, c.name)
			assert.Contains(t, got.Data, "42", c.name)
		case <-time.After(2 * time.Second):
			assert.Fail(t, "notification not received", c.name)
		}
	}
	assertSilent(t, podA, podB)
}

// nats-sse section 2: NATS unreachable at startup is an error, so that the api can fail fast.
func TestBus_ConnectFailsWhenTheServerIsUnreachable(t *testing.T) {
	srv := startServer(t)
	url := srv.ClientURL()
	srv.Shutdown()
	srv.WaitForShutdown()

	_, err := natsbus.Connect(url, sse.NewHub())

	assert.Error(t, err)
}
