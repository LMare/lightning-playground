package authhttp

import (
	"net/http"
	"strings"
)

// authCookie carries the session token.
const authCookie = "lp_auth"

// cookiePolicy sets the session cookie. secureMode is COOKIE_SECURE: "true", "false", or "auto"
// (also any other value), which follows the scheme of the request.
type cookiePolicy struct {
	secureMode string
}

func (p cookiePolicy) secure(r *http.Request) bool {
	switch strings.ToLower(p.secureMode) {
	case "true":
		return true
	case "false":
		return false
	}
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// set gives the token to the browser, until it is closed: the expiry is enforced by the server.
func (p cookiePolicy) set(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, p.cookie(r, token))
}

// clear removes the cookie from the browser.
func (p cookiePolicy) clear(w http.ResponseWriter, r *http.Request) {
	cookie := p.cookie(r, "")
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
}

func (p cookiePolicy) cookie(r *http.Request, token string) *http.Cookie {
	return &http.Cookie{
		Name:     authCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   p.secure(r),
	}
}

func tokenOf(r *http.Request) string {
	cookie, err := r.Cookie(authCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}
