package domain

import (
	"errors"
	"fmt"
)

// PaymentStatus is the state of an outgoing payment.
type PaymentStatus string

const (
	PaymentInitiated PaymentStatus = "INITIATED"
	PaymentInFlight  PaymentStatus = "IN_FLIGHT"
	PaymentSucceeded PaymentStatus = "SUCCEEDED"
	PaymentFailed    PaymentStatus = "FAILED"
	PaymentUnknown   PaymentStatus = "UNKNOWN"
)

var (
	// ErrInvoiceExpired is returned when the invoice being paid has expired.
	ErrInvoiceExpired = errors.New("invoice expired")
	// ErrInvoiceAlreadyPaid is returned when the invoice being paid is already settled.
	ErrInvoiceAlreadyPaid = errors.New("invoice already paid")
)

// PaymentFailureReason is why an outgoing payment failed, mirroring lnrpc.PaymentFailureReason.
// Empty means none (the payment did not fail, or the reason is unknown).
type PaymentFailureReason string

const (
	FailureReasonNone                 PaymentFailureReason = ""
	FailureReasonTimeout              PaymentFailureReason = "timeout"
	FailureReasonNoRoute              PaymentFailureReason = "no_route"
	FailureReasonError                PaymentFailureReason = "error"
	FailureReasonIncorrectPaymentData PaymentFailureReason = "incorrect_payment_details"
	FailureReasonInsufficientBalance  PaymentFailureReason = "insufficient_balance"
	FailureReasonCanceled             PaymentFailureReason = "canceled"
)

// PaymentUpdate is a progress notification about an outgoing payment.
type PaymentUpdate struct {
	AmountSat     int64
	Status        PaymentStatus
	FailureReason PaymentFailureReason
}

// String is the human readable message shown to the user.
func (u PaymentUpdate) String() string {
	return fmt.Sprintf("💸 Paiement de %d sats — statut : %s", u.AmountSat, u.Status)
}
