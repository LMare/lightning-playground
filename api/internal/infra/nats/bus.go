// Package nats is the notification bus over core NATS (plain pub/sub, nothing is stored): what an
// api instance publishes is received by every instance, itself included.
package nats

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	natsgo "github.com/nats-io/nats.go"
)

// Subjects: lp.notify.all, lp.notify.session.<sid>, lp.notify.tab.<sid>.<tab>.
const (
	subjectPrefix = "lp.notify."
	allSubjects   = subjectPrefix + ">"
)

// Bus publishes notifications on NATS and delivers the received ones to the local hub.
type Bus struct{ conn *natsgo.Conn }

var _ sse.Bus = (*Bus)(nil)

// Connect fails if the server cannot be reached. Once connected, the connection is restored for as
// long as it takes; notifications may be lost in the meantime.
func Connect(url string, hub *sse.Hub) (*Bus, error) {
	conn, err := natsgo.Connect(url,
		natsgo.Name("lightning-playground-api"),
		natsgo.MaxReconnects(-1),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			log.Printf("[WARN] disconnected from NATS: %v", err)
		}),
		natsgo.ReconnectHandler(func(*natsgo.Conn) {
			log.Println("[INFO] reconnected to NATS")
		}),
	)
	if err != nil {
		return nil, exception.NewError("Failed to connect to NATS", err)
	}

	// one subscription for all the clients of this instance: the hub filters the audience
	_, err = conn.Subscribe(allSubjects, func(msg *natsgo.Msg) {
		var n sse.Notification
		if err := json.Unmarshal(msg.Data, &n); err != nil {
			log.Printf("[ERROR] invalid notification received from NATS: %v", err)
			return
		}
		hub.Deliver(n)
	})
	if err == nil {
		err = conn.Flush() // the server knows the subscription when Connect returns
	}
	if err != nil {
		conn.Close()
		return nil, exception.NewError("Failed to subscribe to the notifications", err)
	}
	return &Bus{conn: conn}, nil
}

// Publish sends the notification to every instance. It reaches the local clients through the
// subscription, like on the other instances.
func (b *Bus) Publish(n sse.Notification) error {
	subject, err := subjectOf(n.Audience)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(n)
	if err != nil {
		return exception.NewError("Failed to encode a notification", err)
	}
	if err := b.conn.Publish(subject, payload); err != nil {
		return exception.NewError("Failed to publish a notification", err)
	}
	return nil
}

// Ready returns an error when the connection to NATS is not established.
func (b *Bus) Ready() error {
	if status := b.conn.Status(); status != natsgo.CONNECTED {
		return fmt.Errorf("NATS connection is %s", status)
	}
	return nil
}

// Close ends the connection.
func (b *Bus) Close() { b.conn.Close() }

// subjectOf builds the subject of an audience. The ids must be usable as subject tokens.
func subjectOf(a sse.Audience) (string, error) {
	var ids []string
	switch a.Kind {
	case sse.AudienceAll:
	case sse.AudienceSession:
		ids = []string{a.SID}
	case sse.AudienceTab:
		ids = []string{a.SID, a.Tab}
	default:
		return "", fmt.Errorf("unknown audience kind %q", a.Kind)
	}
	for _, id := range ids {
		if id == "" || strings.ContainsAny(id, ".*> \t\r\n") {
			return "", fmt.Errorf("audience id unusable in a subject (kind %q)", a.Kind)
		}
	}
	return subjectPrefix + strings.Join(append([]string{string(a.Kind)}, ids...), "."), nil
}
