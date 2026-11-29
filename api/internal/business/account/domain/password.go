package domain

import "bytes"

// Bounds of a password, in bytes. The upper one is the limit of bcrypt, which would ignore the
// rest: a longer password is rejected, never truncated.
const (
	MinPasswordBytes = 8
	MaxPasswordBytes = 72
)

// ValidateNewPassword checks a password about to be set and its confirmation.
func ValidateNewPassword(password, confirmation []byte) error {
	switch {
	case len(password) < MinPasswordBytes:
		return ErrPasswordTooShort
	case len(password) > MaxPasswordBytes:
		return ErrPasswordTooLong
	case !bytes.Equal(password, confirmation):
		return ErrPasswordMismatch
	}
	return nil
}
