package sse_test

import (
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unavailableBus fails every publication, like a broker that is down.
type unavailableBus struct{}

func (unavailableBus) Publish(sse.Notification) error { return errors.New("bus down") }

// scriptedProgress yields `updates` updates then `end`. It reports how many updates were left
// when it was closed.
type scriptedProgress struct {
	updates int
	end     error
	closed  chan int
}

func (p *scriptedProgress) Recv() (domain.PaymentUpdate, error) {
	if p.updates == 0 {
		return domain.PaymentUpdate{}, p.end
	}
	p.updates--
	return domain.PaymentUpdate{AmountSat: 1, Status: domain.PaymentInFlight}, nil
}

func (p *scriptedProgress) Close() error {
	select {
	case p.closed <- p.updates:
	default:
	}
	return nil
}

// recordingBus keeps what is published.
type recordingBus struct{ sent chan sse.Notification }

func (b recordingBus) Publish(n sse.Notification) error {
	b.sent <- n
	return nil
}

// listProgress yields the updates then `end`.
type listProgress struct {
	updates []domain.PaymentUpdate
	end     error
}

func (p *listProgress) Recv() (domain.PaymentUpdate, error) {
	if len(p.updates) == 0 {
		return domain.PaymentUpdate{}, p.end
	}
	u := p.updates[0]
	p.updates = p.updates[1:]
	return u, nil
}

func (p *listProgress) Close() error { return nil }

// watch returns the first `count` notifications published for the progress.
func watch(t *testing.T, progress *listProgress, count int) []sse.Notification {
	t.Helper()
	recipient, err := domain.NewRecipient(sid, tab1)
	require.NoError(t, err)
	bus := recordingBus{sent: make(chan sse.Notification, 16)}

	sse.NewPaymentNotifier(bus).Watch(recipient, progress)

	var published []sse.Notification
	for len(published) < count {
		select {
		case n := <-bus.sent:
			published = append(published, n)
		case <-time.After(time.Second):
			require.FailNow(t, "missing notification", "got %d of %d", len(published), count)
		}
	}
	return published
}

// refonte-ihm case 8 / ui-polish (I12) case 5: the level and code of an update follow the payment
// status; the data stays plain text, except for FAILED which appends its reason (see
// TestPaymentNotifier_FailureMessageByReason).
func TestPaymentNotifier_LevelFollowsThePaymentStatus(t *testing.T) {
	cases := []struct {
		status domain.PaymentStatus
		level  sse.Level
		code   sse.Code
	}{
		{domain.PaymentInitiated, sse.LevelInfo, ""},
		{domain.PaymentInFlight, sse.LevelInfo, ""},
		{domain.PaymentUnknown, sse.LevelInfo, ""},
		{domain.PaymentSucceeded, sse.LevelSuccess, sse.CodePaymentSucceeded},
		{domain.PaymentFailed, sse.LevelError, sse.CodePaymentFailed},
	}
	for _, c := range cases {
		t.Run(string(c.status), func(t *testing.T) {
			update := domain.PaymentUpdate{AmountSat: 42, Status: c.status}

			got := watch(t, &listProgress{updates: []domain.PaymentUpdate{update}, end: io.EOF}, 1)[0]

			assert.Equal(t, "message", got.Event)
			assert.Equal(t, c.level, got.Level)
			assert.Equal(t, c.code, got.Code)
			if c.status == domain.PaymentFailed {
				assert.Contains(t, got.Data, "payment failed", "default failure message when no reason is set")
			} else {
				assert.Equal(t, update.String(), got.Data)
			}
		})
	}
}

// ui-polish (I11): each LND failure reason gets its own human-readable message, appended to the
// update text; an unknown or absent reason falls back to the default.
func TestPaymentNotifier_FailureMessageByReason(t *testing.T) {
	cases := []struct {
		reason domain.PaymentFailureReason
		want   string
	}{
		{"", "payment failed"},
		{"timeout", "timed out"},
		{"no_route", "no route to the destination"},
		{"error", "payment failed"},
		{"incorrect_payment_details", "payment details rejected by the destination"},
		{"insufficient_balance", "insufficient balance"},
		{"canceled", "canceled"},
	}
	for _, c := range cases {
		t.Run(string(c.reason), func(t *testing.T) {
			update := domain.PaymentUpdate{AmountSat: 42, Status: domain.PaymentFailed, FailureReason: c.reason}

			got := watch(t, &listProgress{updates: []domain.PaymentUpdate{update}, end: io.EOF}, 1)[0]

			assert.Contains(t, got.Data, c.want)
		})
	}
}

// refonte-ihm case 8 / ui-polish (I11): a stream error becomes a readable, specific message; the
// raw error (e.g. "boom") is only logged, never shown.
func TestPaymentNotifier_StreamErrorIsAnError(t *testing.T) {
	cases := []struct {
		name string
		end  error
		want string
	}{
		{"generic error", errors.New("boom"), "The payment failed."},
		{"invoice expired", fmt.Errorf("lnd: %w", domain.ErrInvoiceExpired), "This invoice has expired."},
		{"invoice already paid", fmt.Errorf("lnd: %w", domain.ErrInvoiceAlreadyPaid), "This invoice is already paid."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := watch(t, &listProgress{end: c.end}, 1)[0]

			assert.Equal(t, "error", got.Event)
			assert.Equal(t, sse.LevelError, got.Level)
			assert.Equal(t, sse.CodePaymentFailed, got.Code)
			assert.Equal(t, c.want, got.Data)
		})
	}
}

// port.PaymentNotifier contract: the progress is consumed and closed, even if nothing can be published.
func TestPaymentNotifier_ConsumesAndClosesTheProgress(t *testing.T) {
	for name, end := range map[string]error{"end of stream": io.EOF, "stream error": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			recipient, err := domain.NewRecipient(sid, tab1)
			require.NoError(t, err)
			progress := &scriptedProgress{updates: 3, end: end, closed: make(chan int, 1)}

			sse.NewPaymentNotifier(unavailableBus{}).Watch(recipient, progress)

			select {
			case left := <-progress.closed:
				assert.Zero(t, left, "every update is consumed before closing")
			case <-time.After(time.Second):
				require.FailNow(t, "the progress is never closed")
			}
		})
	}
}
