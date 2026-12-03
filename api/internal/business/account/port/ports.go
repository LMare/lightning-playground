// Package port declares what the account use cases need from the outside.
package port

import (
	"context"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
)

// AccountRepository stores the accounts. A username and a node each belong to one account at most
// (domain.ErrUsernameTaken, domain.ErrNodeAlreadyAssigned); a missing account is
// domain.ErrAccountNotFound.
type AccountRepository interface {
	// Create stores the account, giving it an ID when it has none.
	Create(ctx context.Context, account domain.Account) (domain.Account, error)
	FindByUsername(ctx context.Context, username domain.Username) (domain.Account, error)
	FindByID(ctx context.Context, id string) (domain.Account, error)
	FindAll(ctx context.Context) ([]domain.Account, error)
	// AssignNode gives the node to the account; "" takes its node away.
	AssignNode(ctx context.Context, accountID, nodeID string) error
	UpdatePasswordHash(ctx context.Context, accountID string, hash []byte) error
	AdminExists(ctx context.Context) (bool, error)
	// FindByEmail returns domain.ErrAccountNotFound when no account has the email.
	FindByEmail(ctx context.Context, email domain.Email) (domain.Account, error)
	// UpdateEmail sets the email of the account; "" clears it. domain.ErrEmailTaken when another
	// account has it.
	UpdateEmail(ctx context.Context, accountID string, email domain.Email) error
}

// Message is a plain text mail.
type Message struct {
	To, Subject, Body string
}

// Mailer sends mail.
type Mailer interface {
	Send(ctx context.Context, message Message) error
}

// TokenRepository stores the one-time tokens by the hash of their secret.
type TokenRepository interface {
	// Create stores the token and deletes the unused tokens of the same account and purpose: a new
	// link revokes the previous one.
	Create(ctx context.Context, token domain.Token) error
	// Find returns a token that is unused and not expired at now, else domain.ErrInvalidToken. It
	// only reads.
	Find(ctx context.Context, hash []byte, now time.Time) (domain.Token, error)
	// Consume atomically marks a valid token as used and returns it, else domain.ErrInvalidToken.
	// Of two concurrent calls, one wins.
	Consume(ctx context.Context, hash []byte, now time.Time) (domain.Token, error)
}

// SetupRepository stores the state of the first-run setup, shared by every api instance.
type SetupRepository interface {
	AddCode(ctx context.Context, code domain.SetupCode) error
	// FindValidCode tells whether a code with this hash exists and is not expired at now.
	FindValidCode(ctx context.Context, hash []byte, now time.Time) (bool, error)
	// CompleteSetup atomically claims the setup, creates the admin and deletes every code. Only
	// one call ever succeeds, the others return domain.ErrSetupDone.
	CompleteSetup(ctx context.Context, admin domain.Account) error
}

// SessionRepository stores the sessions by the hash of their token.
type SessionRepository interface {
	Create(ctx context.Context, session domain.Session) error
	// Find returns domain.ErrSessionInvalid when there is no such session.
	Find(ctx context.Context, tokenHash []byte) (domain.Session, error)
	Touch(ctx context.Context, tokenHash []byte, lastSeenAt time.Time) error
	Delete(ctx context.Context, tokenHash []byte) error
	DeleteForAccount(ctx context.Context, accountID string) error
	// DeleteExpired removes the sessions expiring at or before now, or last seen at or before
	// idleSince.
	DeleteExpired(ctx context.Context, now, idleSince time.Time) error
}

// PasswordHasher hashes passwords and checks them against a hash.
type PasswordHasher interface {
	Hash(password []byte) ([]byte, error)
	// Compare returns nil when the password matches the hash.
	Compare(hash, password []byte) error
}

// Clock tells the current time.
type Clock interface {
	Now() time.Time
}

// NodeProvisioner adds nodes to the platform. A platform that cannot returns
// domain.ErrProvisioningUnsupported from both methods.
type NodeProvisioner interface {
	// Requested lists the nodes the platform runs or is starting, oldest first.
	Requested(ctx context.Context) ([]string, error)
	// AddNode asks for one node more than `seen`, the length of Requested the caller saw, and
	// returns its id. domain.ErrProvisioningConflict when the platform no longer has `seen` nodes.
	AddNode(ctx context.Context, seen int) (string, error)
}

// NodeCatalog lists the existing nodes, to which accounts can be assigned.
type NodeCatalog interface {
	GetNodesIds() ([]string, error)
}
