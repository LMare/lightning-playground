package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	config "github.com/Lmare/lightning-playground"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin case 33: every response that issues lp_auth follows COOKIE_SECURE.
func TestCookieSecure(t *testing.T) {
	cases := []struct {
		name, mode, forwardedProto string
		tls, secure                bool
	}{
		{name: "true over http", mode: "true", secure: true},
		{name: "true, proxy says http", mode: "true", forwardedProto: "http", secure: true},
		{name: "false over http", mode: "false"},
		{name: "false, proxy says https", mode: "false", forwardedProto: "https"},
		{name: "false over tls", mode: "false", tls: true},
		{name: "auto over http", mode: "auto"},
		{name: "auto, proxy says http", mode: "auto", forwardedProto: "http"},
		{name: "auto, proxy says https", mode: "auto", forwardedProto: "https", secure: true},
		{name: "auto over tls", mode: "auto", tls: true, secure: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mode := testsupport.WithConfig(func(cfg *config.Config) { cfg.CookieSecure = c.mode })
			base := ""
			if c.tls {
				base = "https://example.com" // httptest sets Request.TLS
			}
			var options []requestOption
			if c.forwardedProto != "" {
				options = append(options, withHeader("X-Forwarded-Proto", c.forwardedProto))
			}
			check := func(step string, rr *httptest.ResponseRecorder) *http.Cookie {
				t.Helper()
				cookie := cookieNamed(rr, authCookie)
				require.NotNil(t, cookie, "%s sets %s (status %d)", step, authCookie, rr.Code)
				assert.Equal(t, c.secure, cookie.Secure, "Secure on %s", step)
				return cookie
			}

			fresh := freshHarness(mode)
			check("setup", send(fresh, http.MethodPost, base+setupPath, validSetupForm(fresh.IssueSetupCode()), options...))

			h := testsupport.NewTestHarness(mode)
			cookie := check("login", send(h, http.MethodPost, base+loginPath,
				loginForm(testsupport.AdminUsername, testsupport.AdminPassword), options...))
			check("password change", send(h, http.MethodPost, base+passwordPath,
				passwordForm(testsupport.AdminPassword, newPassword, newPassword), append(options, withCookies(cookie))...))
		})
	}
}
