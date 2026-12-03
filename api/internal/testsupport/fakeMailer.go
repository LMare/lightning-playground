package testsupport

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// FakeMailer is a port.Mailer that keeps the mails it was given.
type FakeMailer struct {
	mu   sync.Mutex
	sent []port.Message
	err  error
}

var _ port.Mailer = (*FakeMailer)(nil)

// NewFakeMailer builds a mailer that delivers everything.
func NewFakeMailer() *FakeMailer { return &FakeMailer{} }

// SetError makes every Send fail with err, delivering nothing; nil restores delivery.
func (m *FakeMailer) SetError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

func (m *FakeMailer) Send(_ context.Context, message port.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, message)
	return nil
}

// Sent returns the delivered mails, oldest first.
func (m *FakeMailer) Sent() []port.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.sent)
}

// Last returns the last delivered mail, the zero value when none.
func (m *FakeMailer) Last() port.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return port.Message{}
	}
	return m.sent[len(m.sent)-1]
}

// TokenFromLast returns the value of the `token=` parameter in the body of the last mail, "" when
// there is no mail or no such parameter. The value stops at a space, line break or '&'.
func (m *FakeMailer) TokenFromLast() string {
	const marker = "token="
	body := m.Last().Body
	i := strings.Index(body, marker)
	if i < 0 {
		return ""
	}
	rest := body[i+len(marker):]
	if end := strings.IndexAny(rest, " \t\r\n&"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}
