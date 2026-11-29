package authhttp

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

// CSRF refuses the writes a browser sends from another site, on top of the SameSite cookie.
// Clients sending neither Origin nor Sec-Fetch-Site (not browsers) pass.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isWrite(r.Method) && isCrossSite(r) {
			common.Forbidden(w, "Cross-site request refused.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isWrite(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// isCrossSite compares the host of the Origin with the one of the request. The scheme is ignored:
// behind the ingress the api is reached over HTTP while the browser uses HTTPS.
func isCrossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err != nil || !strings.EqualFold(u.Host, r.Host)
}
