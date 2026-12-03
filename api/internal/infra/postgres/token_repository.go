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

const tokenColumns = "token_hash, account_id, purpose, expires_at, used_at, created_at"

// PostgresTokenRepository stores the one-time tokens in the account_tokens table.
type PostgresTokenRepository struct {
	db *sql.DB
}

var _ port.TokenRepository = (*PostgresTokenRepository)(nil)

// NewPostgresTokenRepository builds the token repository.
func NewPostgresTokenRepository(db *sql.DB) *PostgresTokenRepository {
	return &PostgresTokenRepository{db: db}
}

func scanToken(r row) (domain.Token, error) {
	var t domain.Token
	var purpose string
	var usedAt sql.NullTime
	if err := r.Scan(&t.Hash, &t.AccountID, &purpose, &t.ExpiresAt, &usedAt, &t.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Token{}, domain.ErrInvalidToken
		}
		return domain.Token{}, exception.NewError("Query on the account tokens failed", err)
	}
	t.Purpose = domain.TokenPurpose(purpose)
	t.UsedAt = usedAt.Time
	return t, nil
}

// Create stores the token and deletes the unused tokens of the same account and purpose.
func (r *PostgresTokenRepository) Create(ctx context.Context, token domain.Token) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return exception.NewError("Cannot start the creation of a token", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a commit

	// the row of the account is the lock of its tokens: a concurrent Create waits here, then its
	// DELETE sees the token this one inserted, so one unused token per account and purpose is left
	var locked string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE id = $1 FOR UPDATE", token.AccountID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrAccountNotFound
		}
		return mapTokenError(err)
	}
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM account_tokens WHERE account_id = $1 AND purpose = $2 AND used_at IS NULL",
		token.AccountID, string(token.Purpose)); err != nil {
		return mapTokenError(err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO account_tokens (token_hash, account_id, purpose, expires_at, created_at)
		VALUES ($1, $2, $3, $4, COALESCE($5, now()))`,
		token.Hash, token.AccountID, string(token.Purpose), token.ExpiresAt,
		sql.NullTime{Time: token.CreatedAt, Valid: !token.CreatedAt.IsZero()}); err != nil {
		return mapTokenError(err)
	}
	if err := tx.Commit(); err != nil {
		return exception.NewError("Cannot store a token", err)
	}
	return nil
}

// Find returns the token when it is unused and not expired at now.
func (r *PostgresTokenRepository) Find(ctx context.Context, hash []byte, now time.Time) (domain.Token, error) {
	return scanToken(r.db.QueryRowContext(ctx,
		"SELECT "+tokenColumns+" FROM account_tokens WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2",
		hash, now))
}

// Consume marks the token as used in one statement, so only one caller gets it.
func (r *PostgresTokenRepository) Consume(ctx context.Context, hash []byte, now time.Time) (domain.Token, error) {
	return scanToken(r.db.QueryRowContext(ctx,
		`UPDATE account_tokens SET used_at = $2
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2
		RETURNING `+tokenColumns,
		hash, now))
}

func mapTokenError(err error) error {
	return exception.NewError("Query on the account tokens failed", err)
}
