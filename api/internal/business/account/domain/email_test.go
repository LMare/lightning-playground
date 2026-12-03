package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/stretchr/testify/assert"
)

// fake-mailbox case 24
func TestParseEmail_Accepts(t *testing.T) {
	longest := strings.Repeat("a", 254-len("@example.com")) + "@example.com"
	assert.Len(t, longest, 254)

	for input, want := range map[string]string{
		"bob@example.com":            "bob@example.com",
		"Bob@Example.COM":            "bob@example.com",
		"  bob@example.com\t":        "bob@example.com",
		"first.last+tag@example.org": "first.last+tag@example.org",
		longest:                      longest,
	} {
		got, err := domain.ParseEmail(input)
		assert.NoError(t, err, input)
		assert.Equal(t, want, string(got), input)
	}
}

// fake-mailbox case 24
func TestParseEmail_Rejects(t *testing.T) {
	tooLong := strings.Repeat("a", 255-len("@example.com")) + "@example.com"
	assert.Len(t, tooLong, 255)

	for name, input := range map[string]string{
		"display name":        "Bob <bob@example.com>",
		"quoted display name": `"Bob" <bob@example.com>`,
		"no at sign":          "bob.example.com",
		"no local part":       "@example.com",
		"no domain":           "bob@",
		"two addresses":       "a@example.com, b@example.com",
		"too long":            tooLong,
		"line feed":           "bob@example.com\nBcc: evil@example.com",
		"carriage return":     "bob@example.com\rBcc: evil@example.com",
		"crlf in the middle":  "bob\r\n@example.com",
		"space inside":        "bob smith@example.com",
		"only spaces":         "   ",
	} {
		_, err := domain.ParseEmail(input)
		assert.ErrorIs(t, err, domain.ErrInvalidEmail, name)
	}
}

// fake-mailbox case 25 (purposes and lifetimes)
func TestTokenLifetimes(t *testing.T) {
	assert.Equal(t, 72*time.Hour, domain.InviteTTL)
	assert.Equal(t, time.Hour, domain.ResetTTL)
	assert.NotEqual(t, domain.TokenInvite, domain.TokenReset)
	assert.Equal(t, "invite", string(domain.TokenInvite))
	assert.Equal(t, "reset", string(domain.TokenReset))
}
