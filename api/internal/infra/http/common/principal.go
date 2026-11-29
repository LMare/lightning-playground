package common

import (
	"context"
	"net/http"

	account "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	lightning "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
)

type principalKey struct{}

// WithPrincipal records who the request runs for, once authenticated.
func WithPrincipal(ctx context.Context, principal account.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

// PrincipalFrom returns the signed-in account of the request, if there is one.
func PrincipalFrom(ctx context.Context) (account.Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(account.Principal)
	return principal, ok
}

// ViewerOf says which nodes the request may access: every one for the admin, their own for a
// user. Without a principal, none.
func ViewerOf(r *http.Request) lightning.Viewer {
	principal, ok := PrincipalFrom(r.Context())
	if !ok {
		return lightning.NoNodeViewer()
	}
	if principal.IsAdmin() {
		return lightning.AdminViewer()
	}
	id, err := lightning.ParseNodeID(principal.NodeID)
	if err != nil {
		return lightning.NoNodeViewer()
	}
	return lightning.NodeViewer(id)
}

// Forbidden answers 403, to htmx too: nothing is swapped in the page.
func Forbidden(w http.ResponseWriter, message string) {
	w.Header().Add("Vary", "HX-Request")
	http.Error(w, message, http.StatusForbidden)
}
