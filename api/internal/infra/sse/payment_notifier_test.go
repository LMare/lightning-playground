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
