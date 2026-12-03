package bootstrap

import (
	"net/http"

	lightningdomain "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

// withActor tells the lightning context on whose behalf the request of a signed-in account runs,
// which decides the macaroon used on the nodes. It sits inside the authentication, so that no
// handler can forget it. A public request has no account: it is left without actor, and must reach
// no node.
func withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := common.PrincipalFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		var actor lightningdomain.Actor
		if principal.IsAdmin() {
			actor = lightningdomain.AdminActor()
		} else {
			// an account without a node, or with a malformed one, gets the zero node: no access
			node, _ := lightningdomain.ParseNodeID(principal.NodeID)
			actor = lightningdomain.UserActor(principal.AccountID, node)
		}
		next.ServeHTTP(w, r.WithContext(lightningdomain.WithActor(r.Context(), actor)))
	})
}
