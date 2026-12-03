package integration

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	peersrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/peersrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// anonymousHarness lets a request that wrongly reaches a handler fail an assertion instead of
// panicking on a missing mock; reaching a node is recorded in GrpcFactory.Connections.
func anonymousHarness() *testsupport.TestHarness {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1")
	h.GrpcFactory.Err = assert.AnError
	return h
}

func assertNothingHappened(t *testing.T, h *testsupport.TestHarness) {
	t.Helper()
	assert.Empty(t, h.GrpcFactory.Connections, "no node may be reached")
	assert.Len(t, allAccounts(t, h), 1, "no account may be created")
}

// users-admin case 1
func TestAuth_FullPageWithoutSessionRedirectsToLogin(t *testing.T) {
	cookies := map[string][]*http.Cookie{
		"no cookie":     nil,
		"unknown token": {{Name: authCookie, Value: strings.Repeat("a", 64)}},
	}
	for name, c := range cookies {
		for _, page := range protectedPages {
			t.Run(name+" "+page, func(t *testing.T) {
				h := anonymousHarness()

				rr := send(h, http.MethodGet, page, nil, withCookies(c...))

				assertRedirect(t, rr, loginPath, page)
				assertNothingHappened(t, h)
			})
		}
	}
}

// users-admin case 2
func TestAuth_HTMXWithoutSessionIsToldToGoToLogin(t *testing.T) {
	routes := apiRoutes()
	for _, page := range protectedPages {
		routes = append(routes, appRoute{http.MethodGet, page, nil})
	}
	for _, r := range routes {
		t.Run(r.name(), func(t *testing.T) {
			h := anonymousHarness()

			rr := send(h, r.method, r.path, r.form, asHTMX())

			assert.Equal(t, http.StatusUnauthorized, rr.Code)
			assert.Equal(t, loginPath, rr.Header().Get("HX-Redirect"))
			assertNothingHappened(t, h)
		})
	}
}

// users-admin cases 3 and 23: every API route, the event stream included, answers 401 JSON.
func TestAuth_APIWithoutSessionIsUnauthorizedJSON(t *testing.T) {
	for _, r := range apiRoutes() {
		t.Run(r.name(), func(t *testing.T) {
			h := anonymousHarness()

			rr := send(h, r.method, r.path, r.form)

			assert.Equal(t, http.StatusUnauthorized, rr.Code)
			assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
			assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
			var body map[string]any
			assert.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body), "body: %s", rr.Body.String())
			assertNothingHappened(t, h)
		})
	}
}

// users-admin case 4
func TestAuth_LoginAssetsAndProbesArePublic(t *testing.T) {
	h := testsupport.NewTestHarness()

	page := send(h, http.MethodGet, loginPath, nil)

	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Header().Get("Content-Type"), "text/html")
	form := plainForm(t, parseDocument(t, page.Body.String()), loginPath)
	assertFields(t, form, []string{"username", "password"}, "password")
	assertLoadsAnonymously(t, h, page.Body.String())

	for _, asset := range []string{"/asset/js/generic.js", "/asset/css/generic.css", "/asset/img/logo1.png"} {
		assert.Equal(t, http.StatusOK, send(h, http.MethodGet, asset, nil).Code, asset)
	}
	assert.Equal(t, http.StatusOK, doOps(h, http.MethodGet, "/health").Code)

	// the public asset prefix opens nothing else
	for _, path := range []string{"/asset/../node", "/asset/../api/v1/lightning/nodes"} {
		assert.NotEqual(t, http.StatusOK, send(h, http.MethodGet, path, nil).Code, path)
	}
}

// users-admin case 5
func TestLogin_SuccessOpensASession(t *testing.T) {
	h := testsupport.NewTestHarness()

	rr := login(h, testsupport.AdminUsername, testsupport.AdminPassword,
		withCookies(&http.Cookie{Name: sessionCookie, Value: sidA}))

	assertRedirect(t, rr, "/", "login")
	auth := cookieNamed(rr, authCookie)
	require.NotNil(t, auth)
	assert.NotEmpty(t, auth.Value)
	assert.True(t, auth.HttpOnly, "HttpOnly")
	assert.Equal(t, http.SameSiteLaxMode, auth.SameSite, "SameSite=Lax")
	assert.Equal(t, "/", auth.Path)
	assert.False(t, auth.Secure, "auto over plain HTTP")
	assert.Zero(t, auth.MaxAge, "no Max-Age")
	assert.True(t, auth.Expires.IsZero(), "no Expires")

	sid := cookieNamed(rr, sessionCookie)
	require.NotNil(t, sid, "the browser session id is rotated on login")
	assert.Regexp(t, audienceIDRe, sid.Value)
	assert.NotEqual(t, sidA, sid.Value)
	assert.True(t, sid.HttpOnly)

	assertSignedIn(t, h, auth, "after login")
}

// users-admin case 6 (and the credentials are read from the POST body only)
func TestLogin_FailuresAreIndistinguishable(t *testing.T) {
	h := testsupport.NewTestHarness()
	query := "?" + loginForm(testsupport.AdminUsername, testsupport.AdminPassword).Encode()

	attempts := map[string]struct {
		target string
		form   url.Values
	}{
		"wrong password":       {loginPath, loginForm(testsupport.AdminUsername, "not-the-password")},
		"unknown user":         {loginPath, loginForm("nobody", testsupport.AdminPassword)},
		"empty password":       {loginPath, loginForm(testsupport.AdminUsername, "")},
		"credentials in query": {loginPath + query, url.Values{}},
	}

	messages := map[string]string{}
	for name, attempt := range attempts {
		rr := send(h, http.MethodPost, attempt.target, attempt.form)

		assert.Equal(t, http.StatusUnauthorized, rr.Code, name)
		assert.Nil(t, cookieNamed(rr, authCookie), "%s must not set %s", name, authCookie)
		messages[name] = alertText(t, rr.Body.String())
	}
	assert.Equal(t, messages["wrong password"], messages["unknown user"])
	assert.Empty(t, h.SessionRepo.All(), "no session may be created")
}

// users-admin case 7: only issued tokens are accepted, a login never adopts a token chosen before.
func TestSession_OnlyIssuedTokensAreAccepted(t *testing.T) {
	h := testsupport.NewTestHarness()
	forged := &http.Cookie{Name: authCookie, Value: strings.Repeat("ab", 32)}
	assertSignedOut(t, h, forged, "never issued")
	assertSignedOut(t, h, &http.Cookie{Name: authCookie, Value: ""}, "empty")

	rr := login(h, testsupport.AdminUsername, testsupport.AdminPassword, withCookies(forged))
	first := cookieNamed(rr, authCookie)
	require.NotNil(t, first)
	assert.NotEqual(t, forged.Value, first.Value, "no session fixation")
	assertSignedOut(t, h, forged, "still unknown after the login")

	again := login(h, testsupport.AdminUsername, testsupport.AdminPassword, withCookies(first))
	second := cookieNamed(again, authCookie)
	require.NotNil(t, second)
	assert.NotEqual(t, first.Value, second.Value, "each login issues a new token")
	assertSignedIn(t, h, second, "second login")
}

// users-admin case 7: the store never holds the token itself, only its SHA-256.
func TestSession_OnlyTheHashOfTheTokenIsStored(t *testing.T) {
	h := testsupport.NewTestHarness()

	token := loginCookie(t, h, testsupport.AdminUsername, testsupport.AdminPassword).Value

	sessions := h.SessionRepo.All()
	require.Len(t, sessions, 1)
	// the hash of the token, whether taken on the cookie value or on the bytes it encodes
	candidates := [][]byte{[]byte(token)}
	if b, err := hex.DecodeString(token); err == nil {
		candidates = append(candidates, b)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(token); err == nil {
			candidates = append(candidates, b)
		}
	}
	var hashes [][]byte
	for _, c := range candidates {
		sum := sha256.Sum256(c)
		hashes = append(hashes, sum[:])
	}
	assert.Contains(t, hashes, sessions[0].TokenHash)
	assert.Equal(t, requireAccount(t, h, testsupport.AdminUsername).ID, sessions[0].AccountID)
}

// users-admin case 8
func TestLogout_InvalidatesTheSessionAndRotatesTheBrowserID(t *testing.T) {
	for name, options := range map[string][]requestOption{"htmx": {asHTMX()}, "plain": nil} {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			cookie := loginCookie(t, h, testsupport.AdminUsername, testsupport.AdminPassword)
			other := loginCookie(t, h, testsupport.AdminUsername, testsupport.AdminPassword)

			rr := send(h, http.MethodPost, logoutPath, url.Values{},
				append(options, withCookies(cookie, &http.Cookie{Name: sessionCookie, Value: sidA}))...)

			assert.Less(t, rr.Code, http.StatusBadRequest)
			if name == "htmx" {
				assert.True(t, rr.Header().Get("HX-Redirect") == loginPath || rr.Header().Get("HX-Refresh") == "true",
					"the browser must leave the signed-in screen (HX-Redirect: /login or HX-Refresh: true)")
			}
			sid := cookieNamed(rr, sessionCookie)
			require.NotNil(t, sid, "the browser session id is rotated on logout")
			assert.Regexp(t, audienceIDRe, sid.Value)
			assert.NotEqual(t, sidA, sid.Value)
			assertSignedOut(t, h, cookie, "after logout")
			assertRedirect(t, send(h, http.MethodGet, "/node", nil, withCookies(cookie)), loginPath, "old cookie")
			assertSignedIn(t, h, other, "logout ends only its own session")
		})
	}
}

// users-admin case 9: a session ends after 12 idle hours.
func TestSession_IdleExpiry(t *testing.T) {
	h := testsupport.NewTestHarness()
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	h.Clock.Advance(12*time.Hour + time.Minute)

	assertSignedOut(t, h, cookie, "idle for more than 12 hours")
	assertRedirect(t, send(h, http.MethodGet, "/node", nil, withCookies(cookie)), loginPath, "expired session")
}

// users-admin case 9: activity keeps a session alive, but never past 7 days.
func TestSession_AbsoluteExpiry(t *testing.T) {
	h := testsupport.NewTestHarness()
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	// 15 visits, 11 hours apart: 165 hours, never idle for 12
	for visit := 1; visit <= 15; visit++ {
		h.Clock.Advance(11 * time.Hour)
		require.Equal(t, http.StatusOK, sessionStatus(h, cookie), "visit %d, %d hours after login", visit, 11*visit)
	}
	h.Clock.Advance(4 * time.Hour) // 169 hours: past 7 days, only 4 hours idle

	assertSignedOut(t, h, cookie, "older than 7 days")
}

// users-admin case 22
func TestCSRF_CrossSiteWritesAreForbidden(t *testing.T) {
	foreign := map[string]requestOption{
		"foreign origin":         withHeader("Origin", "http://evil.example"),
		"origin with our prefix": withHeader("Origin", "http://example.com.evil.example"),
		"other port":             withHeader("Origin", "http://example.com:8081"),
		"opaque origin":          withHeader("Origin", "null"),
		"cross-site fetch":       withHeader("Sec-Fetch-Site", "cross-site"),
		"cross-site, spoofed host": func(r *http.Request) {
			r.Header.Set("Origin", "http://example.com")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		},
	}
	writes := []appRoute{
		{http.MethodPost, "/api/v1/lightning/peer", url.Values{"id": {"lnd-0"}, "uri": {"02ab@h:9735"}}},
		{http.MethodPut, "/api/v1/lightning/alias", url.Values{"id": {"lnd-0"}, "alias": {"bob"}, "color": {"#000000"}}},
		{http.MethodDelete, "/api/v1/lightning/peer", nil},
		{http.MethodPost, accountsPath, url.Values{"username": {"mallory"}, "password": {userPassword}, "confirm": {userPassword}, "nodeId": {""}}},
		{http.MethodPost, logoutPath, url.Values{}},
		{http.MethodPost, nodePoolPath, url.Values{}},
		{http.MethodPost, setupWalletPath, url.Values{"password": {pwd}, "confirm": {pwd}}},
	}
	for name, header := range foreign {
		for _, r := range writes {
			t.Run(name+" "+r.name(), func(t *testing.T) {
				h := anonymousHarness()
				cookie := h.AdminCookie()

				rr := send(h, r.method, r.path, r.form, withCookies(cookie), header)

				assert.Equal(t, http.StatusForbidden, rr.Code)
				assertNothingHappened(t, h)
				assertSignedIn(t, h, cookie, "a forged request has no effect")
			})
		}
		t.Run(name+" login", func(t *testing.T) {
			h := testsupport.NewTestHarness()

			rr := login(h, testsupport.AdminUsername, testsupport.AdminPassword, header)

			assert.Equal(t, http.StatusForbidden, rr.Code)
			assert.Nil(t, cookieNamed(rr, authCookie))
		})
	}
}

// users-admin case 22
func TestCSRF_SameOriginWritesPass(t *testing.T) {
	cases := map[string]struct {
		host    string
		headers map[string]string
	}{
		"same origin":                 {"example.com", map[string]string{"Origin": "http://example.com"}},
		"https origin behind ingress": {"example.com", map[string]string{"Origin": "https://example.com"}},
		"published port":              {"localhost:3000", map[string]string{"Origin": "http://localhost:3000"}},
		"same-origin fetch":           {"example.com", map[string]string{"Sec-Fetch-Site": "same-origin"}},
		"user initiated":              {"example.com", map[string]string{"Sec-Fetch-Site": "none"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.GrpcFactory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(&lnrpc.ConnectPeerResponse{}, nil)
			h.GrpcFactory.Peers.On("UpdateNodeAnnouncement", mock.Anything, mock.Anything).Return(&peersrpc.NodeAnnouncementUpdateResponse{}, nil)
			options := []requestOption{withCookies(h.AdminCookie()), func(r *http.Request) {
				r.Host = c.host
				for k, v := range c.headers {
					r.Header.Set(k, v)
				}
			}}

			peer := send(h, http.MethodPost, "/api/v1/lightning/peer", url.Values{"id": {"lnd-0"}, "uri": {"02ab@h:9735"}}, options...)
			alias := send(h, http.MethodPut, "/api/v1/lightning/alias", url.Values{"id": {"lnd-0"}, "alias": {"bob"}, "color": {"#000000"}}, options...)

			assert.Equal(t, http.StatusNoContent, peer.Code)
			assert.Equal(t, http.StatusNoContent, alias.Code)
		})
	}
}

// users-admin case 22: reading is not a write, a link from another site keeps working.
func TestCSRF_CrossSiteReadsPass(t *testing.T) {
	h := testsupport.NewTestHarness()

	rr := send(h, http.MethodGet, "/node", nil, withCookies(h.AdminCookie()), withHeader("Sec-Fetch-Site", "cross-site"))

	assert.Equal(t, http.StatusOK, rr.Code)
}
