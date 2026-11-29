package integration

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sessionCookie = "lp_sid"

// audienceIDRe is the format of both the session id and the tab id.
var audienceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// getWithCookie sends a GET with the raw Cookie header (not sanitised by net/http). The context is
// already cancelled so that the blocking SSE handler returns at once.
func getWithCookie(h *testsupport.TestHarness, path, rawCookie string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	if rawCookie != "" {
		req.Header.Set("Cookie", rawCookie)
	}
	req.AddCookie(h.AdminCookie()) // appended to the raw header
	rr := httptest.NewRecorder()
	h.Router.ServeHTTP(rr, req)
	return rr
}

// sessionCookies returns the lp_sid cookies set by the response.
func sessionCookies(rr *httptest.ResponseRecorder) []*http.Cookie {
	var found []*http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookie {
			found = append(found, c)
		}
	}
	return found
}

var sessionRoutes = []string{"/", "/node", "/api/v1/version", "/api/v1/stream-event"}

// nats-sse case 4: a request without lp_sid gets a new browser session cookie.
func TestSession_CookieIssuedWhenMissing(t *testing.T) {
	h := testsupport.NewTestHarness()
	seen := map[string]bool{}

	for _, path := range sessionRoutes {
		cookies := sessionCookies(getWithCookie(h, path, ""))
		if !assert.Len(t, cookies, 1, "%s must set %s", path, sessionCookie) {
			continue
		}
		c := cookies[0]
		assert.Regexp(t, audienceIDRe, c.Value, path)
		assert.True(t, c.HttpOnly, "%s: HttpOnly", path)
		assert.Equal(t, http.SameSiteLaxMode, c.SameSite, "%s: SameSite=Lax", path)
		assert.Equal(t, "/", c.Path, path)
		assert.True(t, c.Expires.IsZero(), "%s: browser session cookie, no Expires", path)
		assert.Zero(t, c.MaxAge, "%s: browser session cookie, no Max-Age", path)
		assert.False(t, seen[c.Value], "%s: every new session gets its own id", path)
		seen[c.Value] = true
	}
}

// nats-sse case 4: a valid cookie is kept.
func TestSession_ValidCookieIsKept(t *testing.T) {
	h := testsupport.NewTestHarness()
	const sid = "0123456789abcdef0123456789abcdef"

	for _, path := range sessionRoutes {
		rr := getWithCookie(h, path, sessionCookie+"="+sid)

		for _, c := range sessionCookies(rr) {
			assert.Equal(t, sid, c.Value, "%s must not replace a valid session id", path)
		}
	}
}

// nats-sse case 4: an invalid cookie is replaced (the id ends up in a NATS subject).
func TestSession_InvalidCookieIsReplaced(t *testing.T) {
	invalid := map[string]string{
		"empty":     "",
		"short":     "abc",
		"31 chars":  strings.Repeat("a", 31),
		"33 chars":  strings.Repeat("a", 33),
		"uppercase": strings.Repeat("A", 32),
		"not hex":   strings.Repeat("g", 32),
		"dot":       strings.Repeat("a", 15) + "." + strings.Repeat("a", 16),
		"wildcard":  ">",
		"star":      "*",
	}
	for name, value := range invalid {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()

			cookies := sessionCookies(getWithCookie(h, "/node", sessionCookie+"="+value))

			require.Len(t, cookies, 1)
			assert.Regexp(t, audienceIDRe, cookies[0].Value)
			assert.NotEqual(t, value, cookies[0].Value)
			assert.True(t, cookies[0].HttpOnly)
			assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)
		})
	}
}

var bodyTagRe = regexp.MustCompile(`<body\b[^<>]*>`)
var hxHeadersRe = regexp.MustCompile(`\shx-headers=(?:'([^']*)'|"([^"]*)")`)

// tabIDsOf returns the tab id found in the sse-connect URL and the one htmx sends with every
// request (hx-headers on <body>).
func tabIDsOf(t *testing.T, page string) (fromStream, fromHeaders string) {
	t.Helper()
	connect := sseLinkRe.FindStringSubmatch(page)
	require.NotNil(t, connect, "the page must declare sse-connect")
	u, err := url.Parse(html.UnescapeString(connect[1]))
	require.NoError(t, err)
	assert.Equal(t, "/api/v1/stream-event", u.Path)

	attr := hxHeadersRe.FindStringSubmatch(bodyTagRe.FindString(page))
	require.NotNil(t, attr, "<body> must declare hx-headers")
	headers := map[string]string{}
	require.NoError(t, json.Unmarshal([]byte(html.UnescapeString(attr[1]+attr[2])), &headers), "hx-headers must be JSON")

	return u.Query().Get("tab"), headers["X-Tab-ID"]
}

// nats-sse case 5: a full render carries the same new tab id in sse-connect and hx-headers.
func TestTab_FullPageRenderCarriesTheTabID(t *testing.T) {
	h := testsupport.NewTestHarness()
	seen := map[string]bool{}

	for _, path := range []string{"/", "/hello", "/node"} {
		for name, rr := range map[string]*httptest.ResponseRecorder{
			"full":            doPlain(h, http.MethodGet, path, nil),
			"full again":      doPlain(h, http.MethodGet, path, nil),
			"history restore": doHistoryRestore(h, path),
		} {
			t.Run(path+" "+name, func(t *testing.T) {
				require.Equal(t, http.StatusOK, rr.Code)

				fromStream, fromHeaders := tabIDsOf(t, rr.Body.String())

				assert.Regexp(t, audienceIDRe, fromStream)
				assert.Equal(t, fromStream, fromHeaders)
				assert.False(t, seen[fromStream], "every full render gets its own tab id")
				seen[fromStream] = true
			})
		}
	}
}

// nats-sse case 5: HTMX navigation keeps the layout, hence the tab id.
func TestTab_HTMXPartialRenderDoesNotRenderTheTabID(t *testing.T) {
	h := testsupport.NewTestHarness()

	for _, path := range []string{"/", "/hello", "/node"} {
		rr := doHTMX(h, http.MethodGet, path, nil)

		require.Equal(t, http.StatusOK, rr.Code, path)
		body := rr.Body.String()
		assert.NotContains(t, body, "sse-connect", path)
		assert.NotContains(t, body, "hx-headers", path)
		assert.NotContains(t, body, "X-Tab-ID", path)
	}
}
