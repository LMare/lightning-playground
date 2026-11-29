package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// PostgresSessionRepository stores the sessions in the sessions table.
type PostgresSessionRepository struct {
	db *sql.DB
}

var _ port.SessionRepository = (*PostgresSessionRepository)(nil)

// NewPostgresSessionRepository builds the session repository.
func NewPostgresSessionRepository(db *sql.DB) *PostgresSessionRepository {
	return &PostgresSessionRepository{db: db}
}

// Create stores a new session.
func (r *PostgresSessionRepository) Create(ctx context.Context, s domain.Session) error {
	return r.exec(ctx, `INSERT INTO sessions (token_hash, account_id, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, s.TokenHash, s.AccountID, s.CreatedAt, s.LastSeenAt, s.ExpiresAt)
}

// Find returns the session of the token hash.
func (r *PostgresSessionRepository) Find(ctx context.Context, tokenHash []byte) (domain.Session, error) {
	var s domain.Session
	err := r.db.QueryRowContext(ctx,
		"SELECT token_hash, account_id, created_at, last_seen_at, expires_at FROM sessions WHERE token_hash = $1", tokenHash).
		Scan(&s.TokenHash, &s.AccountID, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Session{}, domain.ErrSessionInvalid
	}
	if err != nil {
		return domain.Session{}, exception.NewError("Cannot read a session", err)
	}
	return s, nil
}

// Touch records the last activity of a session.
func (r *PostgresSessionRepository) Touch(ctx context.Context, tokenHash []byte, lastSeenAt time.Time) error {
	return r.exec(ctx, "UPDATE sessions SET last_seen_at = $2 WHERE token_hash = $1", tokenHash, lastSeenAt)
}

// Delete removes a session.
func (r *PostgresSessionRepository) Delete(ctx context.Context, tokenHash []byte) error {
	return r.exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", tokenHash)
}

// DeleteForAccount removes every session of an account.
func (r *PostgresSessionRepository) DeleteForAccount(ctx context.Context, accountID string) error {
	return r.exec(ctx, "DELETE FROM sessions WHERE account_id = $1", accountID)
}

// DeleteExpired removes the sessions past their expiry or idle since idleSince.
func (r *PostgresSessionRepository) DeleteExpired(ctx context.Context, now, idleSince time.Time) error {
	return r.exec(ctx, "DELETE FROM sessions WHERE expires_at <= $1 OR last_seen_at <= $2", now, idleSince)
}

func (r *PostgresSessionRepository) exec(ctx context.Context, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return exception.NewError("Query on the sessions failed", err)
	}
	return nil
}
