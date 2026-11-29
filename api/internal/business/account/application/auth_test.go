package application_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The stubs embed their port: calling a method that is not overridden panics, which is the
// assertion that the use case does not need it.

type noAccounts struct{ port.AccountRepository }

func (noAccounts) FindByUsername(context.Context, domain.Username) (domain.Account, error) {
	return domain.Account{}, domain.ErrAccountNotFound
}

func (noAccounts) AdminExists(context.Context) (bool, error) { return false, nil }

type unusedSessions struct{ port.SessionRepository }

// spyHasher records the comparisons; its Compare answers compareErr.
type spyHasher struct {
	compareErr     error
	comparedHashes [][]byte
	comparedInputs [][]byte
}

func (h *spyHasher) Hash(password []byte) ([]byte, error) {
	return append([]byte("hashed:"), password...), nil
}

func (h *spyHasher) Compare(hash, password []byte) error {
	h.comparedHashes = append(h.comparedHashes, bytes.Clone(hash))
	h.comparedInputs = append(h.comparedInputs, bytes.Clone(password))
	return h.compareErr
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

var now = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// users-admin case 27: an unknown username costs a comparison too, and never logs in, even if the
// dummy comparison were to succeed.
func TestLogin_UnknownUsernameStillCompares(t *testing.T) {
	for name, compareErr := range map[string]error{"comparison fails": errors.New("mismatch"), "comparison succeeds": nil} {
		t.Run(name, func(t *testing.T) {
			hasher := &spyHasher{compareErr: compareErr}
			auth := application.NewAuthService(noAccounts{}, unusedSessions{}, hasher, fixedClock{now})

			token, _, err := auth.Login(context.Background(), "nobody", "some-password")

			assert.ErrorIs(t, err, domain.ErrInvalidCredentials)
			assert.Empty(t, token)
			require.Len(t, hasher.comparedHashes, 1)
			assert.NotEmpty(t, hasher.comparedHashes[0], "compared with a dummy hash")
			assert.Equal(t, []byte("some-password"), hasher.comparedInputs[0])
		})
	}
}
