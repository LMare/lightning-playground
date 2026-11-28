package sse

import (
	"errors"
	"fmt"
	"io"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// SSE event names listened to by the layout.
const (
	eventMessage = "message"
	eventError   = "error"
)

// PaymentNotifier publishes payment updates on the notification bus.
type PaymentNotifier struct{ bus Bus }

func NewPaymentNotifier(bus Bus) *PaymentNotifier { return &PaymentNotifier{bus: bus} }

var _ port.PaymentNotifier = (*PaymentNotifier)(nil)

func (n *PaymentNotifier) Watch(recipient domain.Recipient, progress port.PaymentProgress) {
	go n.forward(audienceOf(recipient), progress)
}

// audienceOf targets the tab of the recipient, or its whole session when the tab is unknown.
func audienceOf(recipient domain.Recipient) Audience {
	if recipient.TabID == "" {
		return Audience{Kind: AudienceSession, SID: recipient.SessionID}
	}
	return Audience{Kind: AudienceTab, SID: recipient.SessionID, Tab: recipient.TabID}
}

// forward publishes each update, then the final error if any, and closes the progress.
func (n *PaymentNotifier) forward(audience Audience, progress port.PaymentProgress) {
	defer progress.Close()
	for {
		update, err := progress.Recv()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			log.Printf("[ERROR] payment stream: %v", err)
			n.publish(Notification{Audience: audience, Event: eventError, Level: LevelError, Data: fmt.Sprintf("Error: %s", err)})
			return
		}
		n.publish(Notification{Audience: audience, Event: eventMessage, Level: levelOf(update.Status), Data: encode(update)})
	}
}

// levelOf follows the outcome of the payment; a payment that is not over is an information.
func levelOf(status domain.PaymentStatus) Level {
	switch status {
	case domain.PaymentSucceeded:
		return LevelSuccess
	case domain.PaymentFailed:
		return LevelError
	default:
		return LevelInfo
	}
}

// publish is best effort: a notification that cannot be published is lost.
func (n *PaymentNotifier) publish(notification Notification) {
	if err := n.bus.Publish(notification); err != nil {
		log.Printf("[ERROR] publishing a notification: %v", err)
	}
}
