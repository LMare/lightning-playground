package domain

import "time"

const (
	// SessionLifetime is the longest a session lasts, however active.
	SessionLifetime = 7 * 24 * time.Hour
	// SessionIdleTimeout ends a session that is not used.
	SessionIdleTimeout = 12 * time.Hour
	// SetupCodeLifetime is how long a first-run setup code can be used.
	SetupCodeLifetime = 24 * time.Hour
)

// Session is a signed-in browser. Only the hash of its token is kept.
type Session struct {
	TokenHash  []byte
	AccountID  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// IsValid tells whether the session is neither past its expiry nor idle for too long.
func (s Session) IsValid(now time.Time) bool {
	return now.Before(s.ExpiresAt) && now.Sub(s.LastSeenAt) < SessionIdleTimeout
}

// SetupCode allows the first-run setup. Only its hash is kept.
type SetupCode struct {
	Hash      []byte
	ExpiresAt time.Time
}

// IsValid tells whether the code can still be used.
func (c SetupCode) IsValid(now time.Time) bool {
	return now.Before(c.ExpiresAt)
}
