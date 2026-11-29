package sse

import (
	"errors"
	"io"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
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
			n.publish(Notification{Audience: audience, Event: eventError, Level: LevelError, Code: CodePaymentFailed, Data: paymentErrorMessage(err)})
			return
		}
		n.publish(Notification{Audience: audience, Event: eventMessage, Level: levelOf(update.Status), Code: codeOf(update.Status), Data: dataOf(update)})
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

// dataOf is the text shown for an update: the usual summary, plus the failure reason for FAILED.
func dataOf(update domain.PaymentUpdate) string {
	text := encode(update)
	if update.Status == domain.PaymentFailed {
		text += " — " + failureMessage(update.FailureReason)
	}
	return text
}

// codeOf gives the machine-readable outcome of a payment status, none while it is in progress.
func codeOf(status domain.PaymentStatus) Code {
	switch status {
	case domain.PaymentSucceeded:
		return CodePaymentSucceeded
	case domain.PaymentFailed:
		return CodePaymentFailed
	default:
		return ""
	}
}

// paymentErrorMessage turns a payment stream error into a readable message; the raw error is only
// logged, never shown, whatever it is (mapped or not).
func paymentErrorMessage(err error) string {
	switch {
	case errors.Is(err, domain.ErrInvoiceExpired):
		return "This invoice has expired."
	case errors.Is(err, domain.ErrInvoiceAlreadyPaid):
		return "This invoice is already paid."
	default:
		return "The payment failed."
	}
}

// failureMessage explains a FAILED update from its failure reason.
func failureMessage(reason domain.PaymentFailureReason) string {
	switch reason {
	case domain.FailureReasonInsufficientBalance:
		return "insufficient balance"
	case domain.FailureReasonNoRoute:
		return "no route to the destination"
	case domain.FailureReasonTimeout:
		return "timed out"
	case domain.FailureReasonIncorrectPaymentData:
		return "payment details rejected by the destination"
	case domain.FailureReasonCanceled:
		return "canceled"
	default:
		return "payment failed"
	}
}

// publish is best effort: a notification that cannot be published is lost.
func (n *PaymentNotifier) publish(notification Notification) {
	if err := n.bus.Publish(notification); err != nil {
		log.Printf("[ERROR] publishing a notification: %v", err)
	}
}
