package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	config "github.com/Lmare/lightning-playground"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const setupPassword = "S3tup-Passw0rd!"

// freshHarness starts before setup: no account exists. No node answers.
func freshHarness(options ...testsupport.HarnessOption) *testsupport.TestHarness {
	h := testsupport.NewTestHarnessFresh(options...)
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	h.GrpcFactory.Err = assert.AnError
	return h
}

func setupForm(code, username, password, confirm string) url.Values {
	return url.Values{"code": {code}, "username": {username}, "password": {password}, "confirm": {confirm}}
}

func validSetupForm(code string) url.Values {
	return setupForm(code, "root", setupPassword, setupPassword)
}

// users-admin case 25
func TestSetupRequired_PagesRedirectToSetup(t *testing.T) {
	h := freshHarness()
	pages := append([]string{loginPath}, protectedPages...)

	for _, page := range pages {
		assertRedirect(t, send(h, http.MethodGet, page, nil), setupPath, page)

		htmx := send(h, http.MethodGet, page, nil, asHTMX())
		assert.Equal(t, setupPath, htmx.Header().Get("HX-Redirect"), page)
	}
	posted := login(h, "root", setupPassword)
	assertRedirect(t, posted, setupPath, "POST /login")
	assert.Nil(t, cookieNamed(posted, authCookie))
	assert.Empty(t, h.GrpcFactory.Connections)
}

// users-admin case 25
func TestSetupRequired_APIAnswersUnavailable(t *testing.T) {
	for _, r := range apiRoutes() {
		t.Run(r.name(), func(t *testing.T) {
			h := freshHarness()

			js := send(h, r.method, r.path, r.form)
			htmx := send(h, r.method, r.path, r.form, asHTMX())

			assert.Equal(t, http.StatusServiceUnavailable, js.Code)
			assert.Contains(t, js.Header().Get("Content-Type"), "application/json")
			assert.Contains(t, js.Header().Values("Vary"), "HX-Request")
			assert.JSONEq(t, `{"error":"setup required"}`, js.Body.String())
			assert.Equal(t, setupPath, htmx.Header().Get("HX-Redirect"))
			assert.Empty(t, h.GrpcFactory.Connections)
			assert.Empty(t, allAccounts(t, h))
		})
	}
}

// users-admin case 25
func TestSetupPage_IsPublicAndAsksForTheCode(t *testing.T) {
	h := freshHarness()

	rr := send(h, http.MethodGet, setupPath, nil)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	form := plainForm(t, parseDocument(t, rr.Body.String()), setupPath)
	assertFields(t, form, []string{"code", "username", "password", "confirm"}, "password", "confirm")
	assertLoadsAnonymously(t, h, rr.Body.String())
	assert.Equal(t, http.StatusOK, send(h, http.MethodGet, "/asset/js/generic.js", nil).Code)
	assert.Equal(t, http.StatusOK, doOps(h, http.MethodGet, "/health").Code)
}

// users-admin case 25: the other replica may complete the setup, "not done" is never cached.
func TestSetupRequired_EndsWhenAnotherReplicaCompletesIt(t *testing.T) {
	h := freshHarness()
	assertRedirect(t, send(h, http.MethodGet, "/node", nil), setupPath, "before setup")

	h.CompleteSetup()

	assertRedirect(t, send(h, http.MethodGet, "/node", nil), loginPath, "after setup")
	assert.Equal(t, http.StatusOK, send(h, http.MethodGet, loginPath, nil).Code)
}

// users-admin case 29
func TestSetup_CreatesTheAdmin(t *testing.T) {
	h := freshHarness()
	code := h.IssueSetupCode()
	h.IssueSetupCode() // the other replica: any valid code works

	rr := send(h, http.MethodPost, setupPath, validSetupForm(code),
		withCookies(&http.Cookie{Name: sessionCookie, Value: sidA}))

	assertRedirect(t, rr, setupNodePath, "setup")
	auth := cookieNamed(rr, authCookie)
	require.NotNil(t, auth)
	assert.True(t, auth.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, auth.SameSite)
	sid := cookieNamed(rr, sessionCookie)
	require.NotNil(t, sid, "the browser session id is rotated on setup")
	assert.Regexp(t, audienceIDRe, sid.Value)
	assert.NotEqual(t, sidA, sid.Value)

	require.Len(t, allAccounts(t, h), 1)
	admin := requireAccount(t, h, "root")
	assert.Equal(t, accountdomain.RoleAdmin, admin.Role)
	assert.Equal(t, "lnd-0", admin.NodeID)

	assert.Equal(t, http.StatusOK, send(h, http.MethodGet, accountsPath, nil, withCookies(auth)).Code, "signed in as admin")
	assert.Less(t, send(h, http.MethodGet, setupNodePath, nil, withCookies(auth)).Code, http.StatusBadRequest)
	assertRedirect(t, send(h, http.MethodGet, "/node", nil), loginPath, "setup is done")
	loginCookie(t, h, "root", setupPassword)
}

// users-admin case 29: the admin gets the configured bootstrap node.
func TestSetup_AdminGetsTheConfiguredBootstrapNode(t *testing.T) {
	h := freshHarness(testsupport.WithConfig(func(c *config.Config) { c.BootstrapNode = "lnd-2" }))

	rr := send(h, http.MethodPost, setupPath, validSetupForm(h.IssueSetupCode()))

	assert.Equal(t, http.StatusSeeOther, rr.Code)
	assert.Equal(t, "lnd-2", requireAccount(t, h, "root").NodeID)
}

// assertSetupRefused checks a refused setup and returns the error shown.
func assertSetupRefused(t *testing.T, h *testsupport.TestHarness, target string, form url.Values) string {
	t.Helper()
	rr := send(h, http.MethodPost, target, form)
	assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
	assert.Less(t, rr.Code, http.StatusInternalServerError)
	assert.Nil(t, cookieNamed(rr, authCookie))
	assert.Empty(t, allAccounts(t, h), "no account may be created")
	assert.Empty(t, h.SessionRepo.All(), "no session may be created")
	return alertText(t, rr.Body.String())
}

// users-admin case 30
func TestSetup_BadCodeIsRefused(t *testing.T) {
	t.Run("wrong code", func(t *testing.T) {
		h := freshHarness()
		h.IssueSetupCode()
		assertSetupRefused(t, h, setupPath, validSetupForm("AAAAAAAAAAAAAAAAAAAAAAAAAA"))
	})
	t.Run("missing code", func(t *testing.T) {
		h := freshHarness()
		h.IssueSetupCode()
		form := validSetupForm("")
		form.Del("code")
		assertSetupRefused(t, h, setupPath, form)
	})
	t.Run("empty code, none issued", func(t *testing.T) {
		h := freshHarness()
		assertSetupRefused(t, h, setupPath, validSetupForm(""))
	})
	t.Run("expired code", func(t *testing.T) {
		h := freshHarness()
		code := h.IssueSetupCode()
		h.Clock.Advance(24*time.Hour + time.Minute)
		assertSetupRefused(t, h, setupPath, validSetupForm(code))
	})
	t.Run("code in the query string", func(t *testing.T) {
		h := freshHarness()
		code := h.IssueSetupCode()
		form := validSetupForm("")
		form.Del("code")
		assertSetupRefused(t, h, setupPath+"?code="+url.QueryEscape(code), form)
	})
	t.Run("everything in the query string", func(t *testing.T) {
		h := freshHarness()
		code := h.IssueSetupCode()
		assertSetupRefused(t, h, setupPath+"?"+validSetupForm(code).Encode(), url.Values{})
	})
}

// users-admin case 30: a valid code with invalid input gets readable errors and stays usable.
func TestSetup_InvalidAccountIsRefusedAndTheCodeStaysValid(t *testing.T) {
	h := freshHarness()
	code := h.IssueSetupCode()
	long := strings.Repeat("p", 73)

	username := assertSetupRefused(t, h, setupPath, setupForm(code, "no good", setupPassword, setupPassword))
	short := assertSetupRefused(t, h, setupPath, setupForm(code, "root", "1234567", "1234567"))
	assertSetupRefused(t, h, setupPath, setupForm(code, "root", long, long))
	mismatch := assertSetupRefused(t, h, setupPath, setupForm(code, "root", setupPassword, setupPassword+"x"))
	badCode := assertSetupRefused(t, h, setupPath, validSetupForm("AAAAAAAAAAAAAAAAAAAAAAAAAA"))

	messages := []string{username, short, mismatch, badCode}
	for i := range messages {
		for _, other := range messages[i+1:] {
			assert.NotEqual(t, messages[i], other, "the message tells the causes apart")
		}
	}
	assertRedirect(t, send(h, http.MethodPost, setupPath, validSetupForm(code)), setupNodePath, "same code, valid input")
}

// users-admin case 31
func TestSetup_IsGoneOnceDone(t *testing.T) {
	h := freshHarness()
	used := h.IssueSetupCode()
	unused := h.IssueSetupCode()
	require.Equal(t, http.StatusSeeOther, send(h, http.MethodPost, setupPath, validSetupForm(used)).Code)
	admin := loginCookie(t, h, "root", setupPassword)

	for name, options := range map[string][]requestOption{
		"anonymous":      nil,
		"anonymous htmx": {asHTMX()},
		"admin":          {withCookies(admin)},
	} {
		assert.Equal(t, http.StatusNotFound, send(h, http.MethodGet, setupPath, nil, options...).Code, "GET %s", name)
		for _, code := range []string{used, unused} {
			form := setupForm(code, "second", setupPassword, setupPassword)
			rr := send(h, http.MethodPost, setupPath, form, options...)
			assert.Equal(t, http.StatusNotFound, rr.Code, "POST %s", name)
			assert.Nil(t, cookieNamed(rr, authCookie))
		}
	}
	assert.Len(t, allAccounts(t, h), 1, "no second admin")
}

// users-admin case 31
func TestSetup_IsGoneOnASetUpInstall(t *testing.T) {
	h := testsupport.NewTestHarness()

	assert.Equal(t, http.StatusNotFound, send(h, http.MethodGet, setupPath, nil).Code)
	assert.Equal(t, http.StatusNotFound, send(h, http.MethodPost, setupPath, validSetupForm("AAAAAAAAAAAAAAAAAAAAAAAAAA")).Code)
}

// users-admin design, race between two replicas: the one that loses the atomic claim answers 409.
func TestSetup_LosingTheRaceIsAConflict(t *testing.T) {
	h := freshHarness()
	code := h.IssueSetupCode()
	h.SetupRepo.Claim() // the other replica claims the setup after this one saw it as not done

	rr := send(h, http.MethodPost, setupPath, validSetupForm(code))

	assert.Equal(t, http.StatusConflict, rr.Code)
	assert.Nil(t, cookieNamed(rr, authCookie))
	assert.Empty(t, allAccounts(t, h))
	assert.Empty(t, h.SessionRepo.All())
}
