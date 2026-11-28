package domain

import "errors"

// ErrInvalidRecipient is returned when a recipient has no session.
var ErrInvalidRecipient = errors.New("invalid recipient")

// Recipient designates who asked for an operation and must be told about its progress.
// Both identifiers are opaque to the business.
type Recipient struct {
	SessionID string
	TabID     string // empty: the whole session
}

// NewRecipient requires a session; the tab is optional.
func NewRecipient(sessionID, tabID string) (Recipient, error) {
	if sessionID == "" {
		return Recipient{}, ErrInvalidRecipient
	}
	return Recipient{SessionID: sessionID, TabID: tabID}, nil
}
