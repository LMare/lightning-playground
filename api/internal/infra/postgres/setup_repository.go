package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// PostgresSetupRepository stores the first-run setup in the setup_state and setup_codes tables.
type PostgresSetupRepository struct {
	db *sql.DB
}

var _ port.SetupRepository = (*PostgresSetupRepository)(nil)

// NewPostgresSetupRepository builds the setup repository.
func NewPostgresSetupRepository(db *sql.DB) *PostgresSetupRepository {
	return &PostgresSetupRepository{db: db}
}

// AddCode stores the hash of a new setup code.
func (r *PostgresSetupRepository) AddCode(ctx context.Context, code domain.SetupCode) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO setup_codes (code_hash, expires_at) VALUES ($1, $2)", code.Hash, code.ExpiresAt)
	if err != nil {
		return exception.NewError("Cannot store a setup code", err)
	}
	return nil
}

// FindValidCode tells whether a code with this hash exists and is not expired at now.
func (r *PostgresSetupRepository) FindValidCode(ctx context.Context, hash []byte, now time.Time) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		"SELECT EXISTS (SELECT 1 FROM setup_codes WHERE code_hash = $1 AND expires_at > $2)", hash, now).Scan(&exists)
	if err != nil {
		return false, exception.NewError("Cannot look for a setup code", err)
	}
	return exists, nil
}

// CompleteSetup claims the setup_state singleton, creates the admin and deletes the codes in one
// transaction. A concurrent call waits on the singleton row, then inserts nothing.
func (r *PostgresSetupRepository) CompleteSetup(ctx context.Context, admin domain.Account) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return exception.NewError("Cannot start the setup transaction", err)
	}
	defer tx.Rollback() // no effect once committed

	result, err := tx.ExecContext(ctx, "INSERT INTO setup_state (singleton, completed_at) VALUES (TRUE, now()) ON CONFLICT DO NOTHING")
	if err != nil {
		return exception.NewError("Cannot claim the setup", err)
	}
	claimed, err := result.RowsAffected()
	if err != nil {
		return exception.NewError("Cannot claim the setup", err)
	}
	if claimed == 0 {
		return domain.ErrSetupDone
	}
	if _, err := insertAccount(ctx, tx, admin); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM setup_codes"); err != nil {
		return exception.NewError("Cannot delete the setup codes", err)
	}
	if err := tx.Commit(); err != nil {
		return exception.NewError("Cannot commit the setup", err)
	}
	return nil
}
