package authhttp

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

const (
	loginPath     = "/login"
	setupPath     = "/setup"
	setupNodePath = "/setup/node"
	// apiPathPrefix tells the data and action routes from the pages.
	apiPathPrefix = "/api/"
)

// RequireAuth lets the public requests through, and the others only with a valid session, whose
// principal it puts in the context. While the setup is not done, everything but the public
// requests, and the login page too, leads to the setup page.
func (h *Handler) RequireAuth(isPublic func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public := isPublic(r)
		if public && r.URL.Path != loginPath {
			next.ServeHTTP(w, r)
			return
		}

		done, err := h.setup.IsDone(r.Context())
		if err != nil {
			common.Fail(w, r, "Unable to check the setup.", err)
			return
		}
		if !done {
			redirectOrAnswer(w, r, setupPath, http.StatusServiceUnavailable, "setup required")
			return
		}
		if public {
			next.ServeHTTP(w, r)
			return
		}

		principal, err := h.auth.Authenticate(r.Context(), tokenOf(r))
		if errors.Is(err, domain.ErrSessionInvalid) {
			redirectOrAnswer(w, r, loginPath, http.StatusUnauthorized, "authentication required")
			return
		}
		if err != nil {
			common.Fail(w, r, "Unable to check the session.", err)
			return
		}
		next.ServeHTTP(w, r.WithContext(common.WithPrincipal(r.Context(), principal)))
	})
}

// redirectOrAnswer sends the browser to target: htmx through HX-Redirect, a page request through a
// 303. An API call, or a write without htmx, gets the status and a JSON error; before the setup, a
// page form is redirected too.
func redirectOrAnswer(w http.ResponseWriter, r *http.Request, target string, status int, message string) {
	w.Header().Add("Vary", "HX-Request")
	isPage := !strings.HasPrefix(r.URL.Path, apiPathPrefix)
	isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case common.IsHTMX(r):
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(status)
	case isPage && (isRead || target == setupPath):
		http.Redirect(w, r, target, http.StatusSeeOther)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		// message is a constant of this file, safe to write as is
		io.WriteString(w, `{"error":"`+message+`"}`)
	}
}

// AdminOnly refuses with 403 the signed-in accounts that are not the admin.
func AdminOnly(next func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if principal, ok := common.PrincipalFrom(r.Context()); !ok || !principal.IsAdmin() {
			common.Forbidden(w, "Reserved to the admin.")
			return
		}
		next(w, r)
	}
}
