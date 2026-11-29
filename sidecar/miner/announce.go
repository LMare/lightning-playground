package miner

import (
	"encoding/json"
	"fmt"

	natsgo "github.com/nats-io/nats.go"
)

// Announcer tells the world about a mined block. NATSAnnouncer is the production implementation;
// NoopAnnouncer is used when no NATS_URL is configured.
type Announcer interface {
	Announce(Block) error
}

// NoopAnnouncer mines without announcing anything, for a setup with no NATS.
type NoopAnnouncer struct{}

// Announce does nothing and never fails.
func (NoopAnnouncer) Announce(Block) error { return nil }

// notifySubjectAll mirrors the api's "all clients" subject (api/internal/infra/nats).
const notifySubjectAll = "lp.notify.all"

// notification mirrors the wire format of the api's sse.Notification, for the fields the miner
// sets. It is a deliberate duplication (the miner lives outside api/internal and must not import
// it); the cross-process test in api/internal/infra/nats guards against it drifting.
type notification struct {
	Audience audience `json:"audience"`
	Event    string   `json:"event"`
	Data     string   `json:"data"`
	Level    string   `json:"level,omitempty"`
	Code     string   `json:"code,omitempty"`
}

type audience struct {
	Kind string `json:"kind"`
}

// NATSAnnouncer publishes a mined block on lp.notify.all, in the api's notification wire format.
type NATSAnnouncer struct {
	conn *natsgo.Conn
}

// NewNATSAnnouncer connects to NATS with unlimited reconnection and lets the connection attempt
// happen in the background, so that the miner starts mining even while NATS is down.
func NewNATSAnnouncer(url string) (*NATSAnnouncer, error) {
	conn, err := natsgo.Connect(url,
		natsgo.Name("lightning-playground-miner"),
		natsgo.RetryOnFailedConnect(true),
		natsgo.MaxReconnects(-1),
	)
	if err != nil {
		return nil, fmt.Errorf("connecting to NATS: %w", err)
	}
	return &NATSAnnouncer{conn: conn}, nil
}

// Announce publishes the block-mined notification. The hash is left out of the text: it is too
// long for a toast.
func (a *NATSAnnouncer) Announce(b Block) error {
	n := notification{
		Audience: audience{Kind: "all"},
		Event:    "message",
		Data:     fmt.Sprintf("New block #%d mined. The simnet keeps ticking!", b.Height),
		Level:    "info",
		Code:     "block-mined",
	}
	payload, err := json.Marshal(n)
	if err != nil {
		return fmt.Errorf("encoding block announcement: %w", err)
	}
	if err := a.conn.Publish(notifySubjectAll, payload); err != nil {
		return fmt.Errorf("publishing block announcement: %w", err)
	}
	return a.conn.Flush()
}
