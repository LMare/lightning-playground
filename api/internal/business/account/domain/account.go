// Package domain holds the accounts of the application: who may sign in, with which role and on
// which node.
package domain

import (
	"regexp"
	"strings"
	"time"
)

// Role says what an account may do.
type Role string

const (
	// RoleAdmin sees and drives every node and manages the accounts.
	RoleAdmin Role = "admin"
	// RoleUser acts only on the node assigned to the account.
	RoleUser Role = "user"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_-]{3,32}$`)

// Username identifies an account, always in lower case.
type Username string

// ParseUsername validates a raw username: 3 to 32 characters among letters, digits, '_' and '-'.
// It is case insensitive and returns the lower case form.
func ParseUsername(raw string) (Username, error) {
	name := strings.ToLower(raw)
	if !usernamePattern.MatchString(name) {
		return "", ErrInvalidUsername
	}
	return Username(name), nil
}

// Account is a person who may sign in.
type Account struct {
	ID       string
	Username Username
	Role     Role
	// NodeID is the node assigned to the account, "" for none. It is the raw id: this context
	// does not depend on the lightning one.
	NodeID string
	// Email is the address of the account, "" for none.
	Email        Email
	PasswordHash []byte
	CreatedAt    time.Time
}

// Principal is the signed-in account on whose behalf a request runs.
type Principal struct {
	AccountID string
	Username  Username
	Role      Role
	NodeID    string
}

// PrincipalOf describes an account as a principal.
func PrincipalOf(a Account) Principal {
	return Principal{AccountID: a.ID, Username: a.Username, Role: a.Role, NodeID: a.NodeID}
}

// IsAdmin tells whether the principal has the admin role.
func (p Principal) IsAdmin() bool { return p.Role == RoleAdmin }
