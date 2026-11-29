// Package application holds the account use cases: first-run setup, authentication and account
// administration.
package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// hashSecret is what is stored of a session token or a setup code. Both are random, so a fast hash
// is enough.
func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// openSession creates a session for the account and returns its token, always a new one.
func openSession(ctx context.Context, sessions port.SessionRepository, clock port.Clock, accountID string) (string, error) {
	raw := make([]byte, 32)
	rand.Read(raw) // never returns an error
	token := hex.EncodeToString(raw)

	now := clock.Now()
	if err := sessions.DeleteExpired(ctx, now, now.Add(-domain.SessionIdleTimeout)); err != nil {
		log.Printf("[WARN] cannot delete the expired sessions: %v", err)
	}
	err := sessions.Create(ctx, domain.Session{
		TokenHash:  hashSecret(token),
		AccountID:  accountID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(domain.SessionLifetime),
	})
	if err != nil {
		return "", err
	}
	return token, nil
}
