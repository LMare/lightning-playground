package common

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
)

// The audience of a notification is identified by a browser session (cookie) and a tab (given to
// each full page render). Neither is authentication.

const (
	sessionCookie = "lp_sid"
	tabHeader     = "X-Tab-ID" // sent by htmx, see hx-headers in the layout
)

// audienceIDPattern is strict on purpose: the ids end up in message bus subjects.
var audienceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewAudienceID returns a random 128-bit id, used for sessions and tabs.
func NewAudienceID() string {
	b := make([]byte, 16)
	rand.Read(b) // never returns an error
	return hex.EncodeToString(b)
}

// IsAudienceID tells whether id has the format of a session or tab id.
func IsAudienceID(id string) bool { return audienceIDPattern.MatchString(id) }

// TabID returns the id of the tab that sent the request, or "" if it is missing or invalid.
func TabID(r *http.Request) string {
	if id := r.Header.Get(tabHeader); IsAudienceID(id) {
		return id
	}
	return ""
}

type sessionIDKey struct{}

// WithSession gives every request a browser session id: the one of the lp_sid cookie, or a new
// one set on the response if the cookie is missing or invalid.
func WithSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id string
		if cookie, err := r.Cookie(sessionCookie); err == nil && IsAudienceID(cookie.Value) {
			id = cookie.Value
		} else {
			id = RotateSession(w)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionIDKey{}, id)))
	})
}

// RotateSession gives the browser a new session id and returns it. Called when someone signs in or
// out, so that the next user of the browser gets none of the earlier notifications.
func RotateSession(w http.ResponseWriter) string {
	id := NewAudienceID()
	// no Expires nor MaxAge: it lasts as long as the browser session
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return id
}

// SessionID returns the browser session id set by WithSession, or "" outside of it.
func SessionID(ctx context.Context) string {
	id, _ := ctx.Value(sessionIDKey{}).(string)
	return id
}
