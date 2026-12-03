// Package crypto holds the cryptographic adapters.
package crypto

import (
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	"golang.org/x/crypto/bcrypt"
)

// BcryptHasher hashes passwords with bcrypt.
type BcryptHasher struct {
	cost int
}

var _ port.PasswordHasher = (*BcryptHasher)(nil)

// NewBcryptHasher builds a hasher of the given bcrypt cost.
func NewBcryptHasher(cost int) *BcryptHasher {
	return &BcryptHasher{cost: cost}
}

// Hash returns the salted hash of the password.
func (h *BcryptHasher) Hash(password []byte) ([]byte, error) {
	hash, err := bcrypt.GenerateFromPassword(password, h.cost)
	if err != nil {
		return nil, exception.NewError("Failed to hash a password", err)
	}
	return hash, nil
}

// Compare returns nil when the password matches the hash.
func (h *BcryptHasher) Compare(hash, password []byte) error {
	return bcrypt.CompareHashAndPassword(hash, password)
}
