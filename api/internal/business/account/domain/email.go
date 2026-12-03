package domain

import (
	"net/mail"
	"strings"
	"time"
	"unicode"
)

// maxEmailBytes is the longest address accepted (RFC 5321 path limit).
const maxEmailBytes = 254

// Email is the address of an account, always in lower case. "" means none.
type Email string

// ParseEmail validates a raw address: a bare address (no display name, no list), at most 254
// bytes, without any line break or space. It returns the lower case form.
func ParseEmail(raw string) (Email, error) {
	address := strings.ToLower(strings.TrimSpace(raw))
	if address == "" || len(address) > maxEmailBytes {
		return "", ErrInvalidEmail
	}
	if strings.IndexFunc(address, unicode.IsSpace) >= 0 || strings.ContainsAny(address, "\r\n") {
		return "", ErrInvalidEmail
	}
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Name != "" || parsed.Address != address {
		return "", ErrInvalidEmail
	}
	return Email(address), nil
}

// TokenPurpose says what a one-time token allows.
type TokenPurpose string

const (
	// TokenInvite lets an invited person choose their first password.
	TokenInvite TokenPurpose = "invite"
	// TokenReset lets the owner of an email choose a new password.
	TokenReset TokenPurpose = "reset"
)

// Lifetimes of the tokens.
const (
	InviteTTL = 72 * time.Hour
	ResetTTL  = time.Hour
)

// Token is a one-time token sent by email. Only the hash of the secret is kept.
type Token struct {
	Hash      []byte
	AccountID string
	Purpose   TokenPurpose
	ExpiresAt time.Time
	// UsedAt is the zero time while the token is unused.
	UsedAt    time.Time
	CreatedAt time.Time
}
