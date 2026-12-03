package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	"github.com/lib/pq"
)

// PostgreSQL error codes and the names of the unique constraints of the accounts table.
const (
	uniqueViolation           = "23505"
	invalidTextRepresentation = "22P02" // e.g. an account id that is not a UUID
	usernameConstraint        = "accounts_username_key"
	nodeIDConstraint          = "accounts_node_id_key"
	emailConstraint           = "accounts_email_key"
)

const accountColumns = "id, username, role, node_id, password_hash, created_at, email"

// PostgresAccountRepository stores the accounts in the accounts table.
type PostgresAccountRepository struct {
	db *sql.DB
}

var _ port.AccountRepository = (*PostgresAccountRepository)(nil)

// NewPostgresAccountRepository builds the account repository.
func NewPostgresAccountRepository(db *sql.DB) *PostgresAccountRepository {
	return &PostgresAccountRepository{db: db}
}

// row is what *sql.Row and *sql.Rows have in common.
type row interface{ Scan(dest ...any) error }

// querier is what *sql.DB and *sql.Tx have in common.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func scanAccount(r row) (domain.Account, error) {
	var a domain.Account
	var nodeID, email sql.NullString
	if err := r.Scan(&a.ID, &a.Username, &a.Role, &nodeID, &a.PasswordHash, &a.CreatedAt, &email); err != nil {
		return domain.Account{}, mapAccountError(err)
	}
	a.NodeID = nodeID.String
	a.Email = domain.Email(email.String)
	return a, nil
}

func mapAccountError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrAccountNotFound
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch {
		case pqErr.Code == uniqueViolation && pqErr.Constraint == usernameConstraint:
			return domain.ErrUsernameTaken
		case pqErr.Code == uniqueViolation && pqErr.Constraint == nodeIDConstraint:
			return domain.ErrNodeAlreadyAssigned
		case pqErr.Code == uniqueViolation && pqErr.Constraint == emailConstraint:
			return domain.ErrEmailTaken
		case pqErr.Code == invalidTextRepresentation:
			return domain.ErrAccountNotFound
		}
	}
	return exception.NewError("Query on the accounts failed", err)
}

// nullable stores an empty string as NULL.
func nullable(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

func insertAccount(ctx context.Context, q querier, a domain.Account) (domain.Account, error) {
	createdAt := sql.NullTime{Time: a.CreatedAt, Valid: !a.CreatedAt.IsZero()}
	return scanAccount(q.QueryRowContext(ctx,
		`INSERT INTO accounts (id, username, role, node_id, password_hash, created_at, email)
		VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5, COALESCE($6, now()), $7)
		RETURNING `+accountColumns,
		a.ID, string(a.Username), string(a.Role), nullable(a.NodeID), a.PasswordHash, createdAt, nullable(string(a.Email))))
}

// Create stores the account, giving it an ID when it has none.
func (r *PostgresAccountRepository) Create(ctx context.Context, account domain.Account) (domain.Account, error) {
	return insertAccount(ctx, r.db, account)
}

// FindByUsername returns the account of the username.
func (r *PostgresAccountRepository) FindByUsername(ctx context.Context, username domain.Username) (domain.Account, error) {
	return scanAccount(r.db.QueryRowContext(ctx,
		"SELECT "+accountColumns+" FROM accounts WHERE username = $1", string(username)))
}

// FindByID returns the account of the id.
func (r *PostgresAccountRepository) FindByID(ctx context.Context, id string) (domain.Account, error) {
	return scanAccount(r.db.QueryRowContext(ctx, "SELECT "+accountColumns+" FROM accounts WHERE id = $1", id))
}

// FindAll returns every account, oldest first.
func (r *PostgresAccountRepository) FindAll(ctx context.Context) ([]domain.Account, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT "+accountColumns+" FROM accounts ORDER BY created_at, username")
	if err != nil {
		return nil, exception.NewError("Query on the accounts failed", err)
	}
	defer rows.Close()

	var accounts []domain.Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, exception.NewError("Reading the accounts failed", err)
	}
	return accounts, nil
}

// AssignNode gives the node to the account; "" takes its node away.
func (r *PostgresAccountRepository) AssignNode(ctx context.Context, accountID, nodeID string) error {
	return r.updateOne(ctx, "UPDATE accounts SET node_id = $2 WHERE id = $1", accountID, nullable(nodeID))
}

// UpdatePasswordHash replaces the password hash of the account.
func (r *PostgresAccountRepository) UpdatePasswordHash(ctx context.Context, accountID string, hash []byte) error {
	return r.updateOne(ctx, "UPDATE accounts SET password_hash = $2 WHERE id = $1", accountID, hash)
}

// FindByEmail returns the account of the email.
func (r *PostgresAccountRepository) FindByEmail(ctx context.Context, email domain.Email) (domain.Account, error) {
	return scanAccount(r.db.QueryRowContext(ctx,
		"SELECT "+accountColumns+" FROM accounts WHERE email = $1", string(email)))
}

// UpdateEmail sets the email of the account; "" clears it.
func (r *PostgresAccountRepository) UpdateEmail(ctx context.Context, accountID string, email domain.Email) error {
	return r.updateOne(ctx, "UPDATE accounts SET email = $2 WHERE id = $1", accountID, nullable(string(email)))
}

// updateOne runs an update of one account, which must exist.
func (r *PostgresAccountRepository) updateOne(ctx context.Context, query string, args ...any) error {
	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return mapAccountError(err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return exception.NewError("Update of an account failed", err)
	}
	if count == 0 {
		return domain.ErrAccountNotFound
	}
	return nil
}

// AdminExists tells whether there is an admin account.
func (r *PostgresAccountRepository) AdminExists(ctx context.Context) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM accounts WHERE role = $1)", string(domain.RoleAdmin)).Scan(&exists)
	if err != nil {
		return false, exception.NewError("Cannot look for the admin account", err)
	}
	return exists, nil
}
