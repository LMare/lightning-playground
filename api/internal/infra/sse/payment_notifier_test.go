package sse_test

import (
	"errors"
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

// refonte-ihm case 8: the level of an update follows the payment status; the data stays plain text.
func TestPaymentNotifier_LevelFollowsThePaymentStatus(t *testing.T) {
	cases := []struct {
		status domain.PaymentStatus
		level  sse.Level
	}{
		{domain.PaymentInitiated, sse.LevelInfo},
		{domain.PaymentInFlight, sse.LevelInfo},
		{domain.PaymentUnknown, sse.LevelInfo},
		{domain.PaymentSucceeded, sse.LevelSuccess},
		{domain.PaymentFailed, sse.LevelError},
	}
	for _, c := range cases {
		t.Run(string(c.status), func(t *testing.T) {
			update := domain.PaymentUpdate{AmountSat: 42, Status: c.status}

			got := watch(t, &listProgress{updates: []domain.PaymentUpdate{update}, end: io.EOF}, 1)[0]

			assert.Equal(t, "message", got.Event)
			assert.Equal(t, c.level, got.Level)
			assert.Equal(t, update.String(), got.Data)
		})
	}
}

// refonte-ihm case 8
func TestPaymentNotifier_StreamErrorIsAnError(t *testing.T) {
	got := watch(t, &listProgress{end: errors.New("boom")}, 1)[0]

	assert.Equal(t, "error", got.Event)
	assert.Equal(t, sse.LevelError, got.Level)
	assert.Equal(t, "Error: boom", got.Data)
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
