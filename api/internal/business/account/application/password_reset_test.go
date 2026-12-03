package application_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fake-mailbox case 25 (slice C): the use cases of the reset link. The stubs embed their port, so a
// call that is not overridden panics.

const resetBaseURL = "http://app.test"

// resetRecorder is the order in which the use case touched its ports.
type resetRecorder struct{ calls []string }

func (r *resetRecorder) add(call string) { r.calls = append(r.calls, call) }

type resetAccounts struct {
	port.AccountRepository
	rec      *resetRecorder
	byEmail  map[domain.Email]domain.Account
	updated  map[string][]byte
	lookedUp []domain.Email
}

func (r *resetAccounts) FindByEmail(_ context.Context, email domain.Email) (domain.Account, error) {
	r.lookedUp = append(r.lookedUp, email)
	if a, ok := r.byEmail[email]; ok {
		return a, nil
	}
	return domain.Account{}, domain.ErrAccountNotFound
}

func (r *resetAccounts) UpdatePasswordHash(_ context.Context, id string, hash []byte) error {
	r.rec.add("update-password")
	r.updated[id] = hash
	return nil
}

type resetTokens struct {
	port.TokenRepository
	rec          *resetRecorder
	valid        map[string]domain.Token
	created      []domain.Token
	consumeCalls int
	createErr    error
}

func (r *resetTokens) Create(_ context.Context, token domain.Token) error {
	if r.createErr != nil {
		return r.createErr
	}
	r.created = append(r.created, token)
	r.valid[string(token.Hash)] = token
	return nil
}

func (r *resetTokens) Find(_ context.Context, hash []byte, at time.Time) (domain.Token, error) {
	token, ok := r.valid[string(hash)]
	if !ok || !token.ExpiresAt.After(at) {
		return domain.Token{}, domain.ErrInvalidToken
	}
	return token, nil
}

func (r *resetTokens) Consume(ctx context.Context, hash []byte, at time.Time) (domain.Token, error) {
	r.rec.add("consume")
	r.consumeCalls++
	token, err := r.Find(ctx, hash, at)
	if err != nil {
		return domain.Token{}, err
	}
	delete(r.valid, string(hash))
	return token, nil
}

type resetSessions struct {
	port.SessionRepository
	rec     *resetRecorder
	deleted []string
}

func (r *resetSessions) DeleteForAccount(_ context.Context, id string) error {
	r.rec.add("delete-sessions")
	r.deleted = append(r.deleted, id)
	return nil
}

type resetMailer struct {
	sent []port.Message
	err  error
}

func (m *resetMailer) Send(_ context.Context, message port.Message) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, message)
	return nil
}

type resetFixture struct {
	service  *application.PasswordResetService
	accounts *resetAccounts
	tokens   *resetTokens
	sessions *resetSessions
	mailer   *resetMailer
	rec      *resetRecorder
}

const resetAccountID = "alice-id"

func newResetFixture() *resetFixture {
	rec := &resetRecorder{}
	f := &resetFixture{
		rec: rec,
		accounts: &resetAccounts{rec: rec, updated: map[string][]byte{}, byEmail: map[domain.Email]domain.Account{
			"alice@example.test": {ID: resetAccountID, Username: "alice", Email: "alice@example.test"},
		}},
		tokens:   &resetTokens{rec: rec, valid: map[string]domain.Token{}},
		sessions: &resetSessions{rec: rec},
		mailer:   &resetMailer{},
	}
	f.service = application.NewPasswordResetService(f.accounts, f.tokens, f.sessions, &spyHasher{}, fixedClock{now}).
		WithMailer(f.mailer, resetBaseURL)
	return f
}

// secretOf extracts the token of the mailed link.
func secretOf(t *testing.T, message port.Message) string {
	t.Helper()
	_, after, found := strings.Cut(message.Body, resetBaseURL+"/set-password?token=")
	require.True(t, found, "the body holds the link: %q", message.Body)
	if end := strings.IndexAny(after, " \t\r\n&"); end >= 0 {
		after = after[:end]
	}
	return after
}

func TestRequestReset_KnownEmailGetsAResetLink(t *testing.T) {
	f := newResetFixture()

	require.NoError(t, f.service.RequestReset(context.Background(), "alice@example.test"))

	require.Len(t, f.mailer.sent, 1)
	assert.Equal(t, "alice@example.test", f.mailer.sent[0].To)
	secret := secretOf(t, f.mailer.sent[0])
	require.Len(t, f.tokens.created, 1)
	token := f.tokens.created[0]
	sum := sha256.Sum256([]byte(secret))
	assert.Equal(t, sum[:], token.Hash, "only the hash is stored")
	assert.Equal(t, domain.TokenReset, token.Purpose)
	assert.Equal(t, resetAccountID, token.AccountID)
	assert.Equal(t, now.Add(domain.ResetTTL), token.ExpiresAt, "a reset link lives ResetTTL")
	assert.Equal(t, time.Hour, domain.ResetTTL)
	assert.Equal(t, 72*time.Hour, domain.InviteTTL)
}

func TestRequestReset_NeverTellsWhetherTheEmailExists(t *testing.T) {
	cases := map[string]struct {
		email string
		setup func(*resetFixture)
	}{
		"unknown email":     {"ghost@example.test", nil},
		"malformed email":   {"not-an-email", nil},
		"display name form": {"Alice <alice@example.test>", nil},
		"header injection":  {"alice@example.test\r\nBcc: eve@example.test", nil},
		"empty":             {"", nil},
		"mailer failure":    {"alice@example.test", func(f *resetFixture) { f.mailer.err = errors.New("smtp down") }},
		"known email, no mail": {"alice@example.test", func(f *resetFixture) {
			f.service = application.NewPasswordResetService(f.accounts, f.tokens, f.sessions, &spyHasher{}, fixedClock{now})
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture()
			if c.setup != nil {
				c.setup(f)
			}

			err := f.service.RequestReset(context.Background(), c.email)

			assert.NoError(t, err)
			assert.Empty(t, f.mailer.sent)
		})
	}
}

func TestRequestReset_NormalisesTheEmail(t *testing.T) {
	f := newResetFixture()

	require.NoError(t, f.service.RequestReset(context.Background(), "  Alice@Example.TEST "))

	require.Len(t, f.mailer.sent, 1)
	assert.Equal(t, "alice@example.test", f.mailer.sent[0].To)
}

func TestSetPassword_ChecksThePasswordBeforeUsingTheLink(t *testing.T) {
	f := newResetFixture()
	require.NoError(t, f.service.RequestReset(context.Background(), "alice@example.test"))
	secret := secretOf(t, f.mailer.sent[0])
	long := strings.Repeat("p", 73)

	for name, c := range map[string]struct {
		password, confirm string
		want              error
	}{
		"too short":  {"1234567", "1234567", domain.ErrPasswordTooShort},
		"too long":   {long, long, domain.ErrPasswordTooLong},
		"mismatch":   {"long-enough-1", "long-enough-2", domain.ErrPasswordMismatch},
		"no confirm": {"long-enough-1", "", domain.ErrPasswordMismatch},
	} {
		err := f.service.SetPassword(context.Background(), secret, c.password, c.confirm)

		assert.ErrorIs(t, err, c.want, name)
	}
	assert.Zero(t, f.tokens.consumeCalls, "a typo does not burn the link")
	assert.Empty(t, f.accounts.updated)
	assert.Empty(t, f.sessions.deleted)
	assert.NoError(t, f.service.CheckToken(context.Background(), secret), "the link still works")
}

func TestSetPassword_BadPasswordOnADeadLinkIsAnInvalidLink(t *testing.T) {
	f := newResetFixture()

	err := f.service.SetPassword(context.Background(), "no-such-token", "short", "short")

	assert.ErrorIs(t, err, domain.ErrInvalidToken, "no form is shown again for a dead link")
	assert.Zero(t, f.tokens.consumeCalls)
}

func TestSetPassword_UsesTheLinkThenSetsThePasswordThenEndsTheSessions(t *testing.T) {
	f := newResetFixture()
	require.NoError(t, f.service.RequestReset(context.Background(), "alice@example.test"))
	secret := secretOf(t, f.mailer.sent[0])

	require.NoError(t, f.service.SetPassword(context.Background(), secret, "brand-new-password", "brand-new-password"))

	assert.Equal(t, []string{"consume", "update-password", "delete-sessions"}, f.rec.calls)
	assert.Equal(t, []byte("hashed:brand-new-password"), f.accounts.updated[resetAccountID])
	assert.Equal(t, []string{resetAccountID}, f.sessions.deleted)

	again := f.service.SetPassword(context.Background(), secret, "another-password", "another-password")
	assert.ErrorIs(t, again, domain.ErrInvalidToken, "the link is single use")
	assert.Equal(t, []byte("hashed:brand-new-password"), f.accounts.updated[resetAccountID])
}
