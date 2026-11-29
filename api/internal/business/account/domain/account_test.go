package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/stretchr/testify/assert"
)

// users-admin case 26
func TestParseUsername(t *testing.T) {
	for input, want := range map[string]string{
		"bob":                   "bob",
		"Alice":                 "alice",
		"a_b-9":                 "a_b-9",
		strings.Repeat("a", 32): strings.Repeat("a", 32),
	} {
		got, err := domain.ParseUsername(input)
		assert.NoError(t, err, input)
		assert.Equal(t, want, string(got), input)
	}

	for _, input := range []string{"", "ab", strings.Repeat("a", 33), "al ice", " alice", "al.ice", "al/ice", "al@ice", "alicé", "alice\n", "<b>"} {
		_, err := domain.ParseUsername(input)
		assert.ErrorIs(t, err, domain.ErrInvalidUsername, "%q", input)
	}
}

// users-admin case 26: the bounds are in bytes, a password is never truncated.
func TestValidateNewPassword(t *testing.T) {
	cases := []struct {
		name     string
		password string
		want     error
	}{
		{"7 bytes", "1234567", domain.ErrPasswordTooShort},
		{"empty", "", domain.ErrPasswordTooShort},
		{"8 bytes", "12345678", nil},
		{"72 bytes", strings.Repeat("a", 72), nil},
		{"73 bytes", strings.Repeat("a", 73), domain.ErrPasswordTooLong},
		{"4 characters, 8 bytes", strings.Repeat("é", 4), nil},
		{"3 characters, 7 bytes", "€€a", domain.ErrPasswordTooShort},
		{"36 characters, 72 bytes", strings.Repeat("é", 36), nil},
		{"37 characters, 73 bytes", strings.Repeat("é", 36) + "a", domain.ErrPasswordTooLong},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.ValidateNewPassword([]byte(c.password), []byte(c.password))
			if c.want == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, c.want)
			}
		})
	}

	assert.ErrorIs(t, domain.ValidateNewPassword([]byte("12345678"), []byte("12345679")), domain.ErrPasswordMismatch)
	assert.ErrorIs(t, domain.ValidateNewPassword([]byte("12345678"), nil), domain.ErrPasswordMismatch)
}

// users-admin case 26: 7 days at most, 12 hours idle at most.
func TestSession_IsValid(t *testing.T) {
	const week = 7 * 24 * time.Hour
	created := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	session := func(lastSeen time.Time) domain.Session {
		return domain.Session{CreatedAt: created, LastSeenAt: lastSeen, ExpiresAt: created.Add(week)}
	}

	idle := session(created.Add(time.Hour))
	assert.True(t, idle.IsValid(created.Add(13*time.Hour-time.Second)), "just under 12 hours idle")
	assert.False(t, idle.IsValid(created.Add(13*time.Hour+time.Second)), "just over 12 hours idle")

	active := session(created.Add(week - time.Hour))
	assert.True(t, active.IsValid(created.Add(week-time.Second)), "just under 7 days")
	assert.False(t, active.IsValid(created.Add(week+time.Second)), "just over 7 days")
}

// users-admin case 26
func TestSetupCode_IsValid(t *testing.T) {
	expiry := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	code := domain.SetupCode{Hash: []byte("hash"), ExpiresAt: expiry}

	assert.True(t, code.IsValid(expiry.Add(-time.Second)))
	assert.False(t, code.IsValid(expiry.Add(time.Second)))
}
