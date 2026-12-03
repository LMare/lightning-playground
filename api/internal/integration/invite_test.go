package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// fake-mailbox, slice B: invite by email, resend, and the public /set-password page.

const (
	invitationPath  = "/api/v1/accounts/invitation"
	setPasswordPath = "/set-password"

	invitedPassword = "Inv1ted-Passw0rd"
)

// a token is 32 random bytes in hex
var tokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func inviteForm(username, email, nodeID string) url.Values {
	return url.Values{"username": {username}, "email": {email}, "password": {""}, "confirm": {""}, "nodeId": {nodeID}}
}

func resendForm(accountID string) url.Values { return url.Values{"accountId": {accountID}} }

func setPasswordForm(token, password, confirm string) url.Values {
	return url.Values{"token": {token}, "password": {password}, "confirm": {confirm}}
}

func asAdmin(h *testsupport.TestHarness) requestOption { return withCookies(h.AdminCookie()) }

// withHost sets the Host header of the request.
func withHost(host string) requestOption { return func(r *http.Request) { r.Host = host } }

// invite creates the user as the admin, by email only, and returns the token of the mail sent.
func invite(t *testing.T, h *testsupport.TestHarness, username, email, nodeID string) string {
	t.Helper()
	before := len(h.Mailer.Sent())
	rr := send(h, http.MethodPost, accountsPath, inviteForm(username, email, nodeID), asAdmin(h))
	assertAccepted(t, rr, "invitation of "+username)
	require.Len(t, h.Mailer.Sent(), before+1, "one mail per invitation")
	token := h.Mailer.TokenFromLast()
	require.Regexp(t, tokenRe, token)
	return token
}

func openLink(h *testsupport.TestHarness, token string) *httptest.ResponseRecorder {
	return send(h, http.MethodGet, setPasswordPath+"?token="+url.QueryEscape(token), nil)
}

func submitPassword(h *testsupport.TestHarness, token, password string) *httptest.ResponseRecorder {
	return send(h, http.MethodPost, setPasswordPath, setPasswordForm(token, password, password))
}

// assertLinkRefused checks the page of a link that is unknown, expired or used: always the same
// 400 with a readable reason, and the token is not shown again.
func assertLinkRefused(t *testing.T, rr *httptest.ResponseRecorder, token, msg string) {
	t.Helper()
	assert.Equal(t, http.StatusBadRequest, rr.Code, msg)
	assert.NotEmpty(t, alertText(t, rr.Body.String()), msg)
	if token != "" {
		assert.NotContains(t, rr.Body.String(), token, "%s: an invalid token is not echoed", msg)
	}
}

func assertNoMail(t *testing.T, h *testsupport.TestHarness, msg string) {
	t.Helper()
	assert.Empty(t, h.Mailer.Sent(), msg)
}

// assertEveryFieldHasALabel checks that each visible field has an id and a label for it.
func assertEveryFieldHasALabel(t *testing.T, root *html.Node) {
	t.Helper()
	labelled := map[string]bool{}
	for _, l := range elementsWhere(root, withTag("label")) {
		labelled[valueOf(l, "for")] = true
	}
	fields := elementsWhere(root, func(n *html.Node) bool {
		switch n.Data {
		case "select", "textarea":
			return true
		case "input":
			switch valueOf(n, "type") {
			case "hidden", "submit", "button":
				return false
			}
			return true
		}
		return false
	})
	for _, f := range fields {
		id := valueOf(f, "id")
		assert.NotEmpty(t, id, "field %q has an id", valueOf(f, "name"))
		assert.True(t, labelled[id], "field %q (#%s) has a label for it", valueOf(f, "name"), id)
	}
}

// fake-mailbox case 1
func TestInvite_AdminInvitesByEmail(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()

			rr := send(h, http.MethodPost, accountsPath, inviteForm("Bob", "  Bob@Example.TEST ", "lnd-2"), append(options, asAdmin(h))...)

			assertAccepted(t, rr, "invitation")
			mails := h.Mailer.Sent()
			require.Len(t, mails, 1)
			assert.Equal(t, "bob@example.test", mails[0].To, "the address is normalised")
			assert.NotEmpty(t, strings.TrimSpace(mails[0].Subject))
			token := h.Mailer.TokenFromLast()
			assert.Regexp(t, tokenRe, token)
			assert.Contains(t, mails[0].Body, "http://app.test/set-password?token="+token, "link built from APP_BASE_URL")

			bob := requireAccount(t, h, "bob")
			assert.Equal(t, accountdomain.Email("bob@example.test"), bob.Email)
			assert.Equal(t, accountdomain.RoleUser, bob.Role)
			assert.Equal(t, "lnd-2", bob.NodeID)

			list := send(h, http.MethodGet, accountsPath, nil, asAdmin(h))
			require.Equal(t, http.StatusOK, list.Code)
			var accounts []map[string]any
			require.NoError(t, json.Unmarshal(list.Body.Bytes(), &accounts))
			emails := map[string]any{}
			for _, a := range accounts {
				name, _ := a["username"].(string)
				emails[name] = a["email"]
			}
			assert.Equal(t, "bob@example.test", emails["bob"], "the account is listed with its email")
			assert.Contains(t, []any{nil, ""}, emails[testsupport.AdminUsername], "no email: absent or empty")
		})
	}
}

// fake-mailbox case 1 (security): the link comes from APP_BASE_URL, never from the request Host.
func TestInvite_LinkIgnoresTheHostHeader(t *testing.T) {
	h := accountsHarness()

	rr := send(h, http.MethodPost, accountsPath, inviteForm("bob", "bob@example.test", ""), asAdmin(h),
		withHost("evil.test"), withHeader("X-Forwarded-Host", "evil.test"), withHeader("X-Forwarded-Proto", "https"))

	assertAccepted(t, rr, "invitation")
	body := h.Mailer.Last().Body
	assert.Contains(t, body, "http://app.test/set-password?token=")
	assert.NotContains(t, body, "evil.test")
}

// fake-mailbox case 2: nobody can log in before the link is used.
func TestInvite_NoLoginBeforeThePasswordIsSet(t *testing.T) {
	h := accountsHarness()
	invite(t, h, "bob", "bob@example.test", "")

	for _, password := range []string{"", "password", userPassword, "bob@example.test", invitedPassword} {
		assert.Equal(t, http.StatusUnauthorized, login(h, "bob", password).Code, "password %q", password)
	}
	assert.NotEmpty(t, requireAccount(t, h, "bob").PasswordHash, "an unusable hash is stored")
}

// fake-mailbox case 3 and 23: the HTML contract of the page opened from the mail.
func TestSetPasswordPage_Form(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")

	rr := openLink(h, token)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store")
	assert.Equal(t, "no-referrer", rr.Header().Get("Referrer-Policy"))
	doc := parseDocument(t, rr.Body.String())
	form := plainForm(t, doc, setPasswordPath)
	assertFields(t, form, []string{"token", "password", "confirm"}, "password", "confirm")
	hidden := one(t, form, withValue("name", "token"), "token field")
	assert.Equal(t, "hidden", valueOf(hidden, "type"))
	assert.Equal(t, token, valueOf(hidden, "value"))
	assertEveryFieldHasALabel(t, form)
	assertLoadsAnonymously(t, h, rr.Body.String())
}

// fake-mailbox case 3: the same headers on the refusal pages, which are public pages too.
func TestSetPasswordPage_RefusalSendsTheSameHeaders(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")

	for name, rr := range map[string]*httptest.ResponseRecorder{
		"unknown link":           openLink(h, strings.Repeat("a", 64)),
		"post of an unknown":     submitPassword(h, strings.Repeat("b", 64), invitedPassword),
		"post of a bad password": send(h, http.MethodPost, setPasswordPath, setPasswordForm(token, "short", "short")),
	} {
		assert.Contains(t, rr.Header().Get("Cache-Control"), "no-store", name)
		assert.Equal(t, "no-referrer", rr.Header().Get("Referrer-Policy"), name)
	}
}

// fake-mailbox case 4
func TestSetPassword_InviteOpensTheAccount(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "lnd-2")

	rr := submitPassword(h, token, invitedPassword)

	assert.Equal(t, http.StatusSeeOther, rr.Code)
	location, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, loginPath, location.Path)
	assert.NotContains(t, rr.Header().Get("Location"), token, "the token is not in a redirect")
	assert.Nil(t, cookieNamed(rr, authCookie), "no session is opened: the user signs in")

	cookie := loginCookie(t, h, "bob", invitedPassword)
	assert.Equal(t, []string{"lnd-2"}, listedNodes(t, send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie))))
	assert.Equal(t, "lnd-2", requireAccount(t, h, "bob").NodeID)
}

// fake-mailbox case 5
func TestSetPassword_TokenIsSingleUse(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")
	require.Equal(t, http.StatusSeeOther, submitPassword(h, token, invitedPassword).Code)
	before := requireAccount(t, h, "bob")

	again := submitPassword(h, token, "An0ther-Passw0rd")

	assertLinkRefused(t, again, token, "second use")
	assertLinkRefused(t, openLink(h, token), token, "opening a used link")
	assert.Equal(t, before.PasswordHash, requireAccount(t, h, "bob").PasswordHash, "nothing changed")
	loginCookie(t, h, "bob", invitedPassword)
	assert.Equal(t, http.StatusUnauthorized, login(h, "bob", "An0ther-Passw0rd").Code)
}

// fake-mailbox case 6: the link lives 72 hours.
func TestSetPassword_InviteExpires(t *testing.T) {
	for name, tc := range map[string]struct {
		after   time.Duration
		accepts bool
	}{
		"one second before the end": {accountdomain.InviteTTL - time.Second, true},
		"one second after the end":  {accountdomain.InviteTTL + time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := accountsHarness()
			token := invite(t, h, "bob", "bob@example.test", "")
			h.Clock.Advance(tc.after)

			page := openLink(h, token)
			rr := submitPassword(h, token, invitedPassword)

			if tc.accepts {
				assert.Equal(t, http.StatusOK, page.Code)
				assert.Equal(t, http.StatusSeeOther, rr.Code)
				loginCookie(t, h, "bob", invitedPassword)
				return
			}
			assertLinkRefused(t, page, token, "opening an expired link")
			assertLinkRefused(t, rr, token, "using an expired link")
			assert.Equal(t, http.StatusUnauthorized, login(h, "bob", invitedPassword).Code)
		})
	}
}

// fake-mailbox case 7: a typo does not burn the link, and the reason is given.
func TestSetPassword_BadPasswordKeepsTheLink(t *testing.T) {
	long := strings.Repeat("p", 73)
	cases := map[string]url.Values{
		"password of 7 bytes":  setPasswordForm("", "1234567", "1234567"),
		"password of 73 bytes": setPasswordForm("", long, long),
		"confirmation differs": setPasswordForm("", invitedPassword, invitedPassword+"x"),
		"missing confirmation": setPasswordForm("", invitedPassword, ""),
	}
	messages := map[string]string{}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			h := accountsHarness()
			token := invite(t, h, "bob", "bob@example.test", "")
			form.Set("token", token)
			before := requireAccount(t, h, "bob")

			rr := send(h, http.MethodPost, setPasswordPath, form)

			assert.Equal(t, http.StatusBadRequest, rr.Code)
			messages[name] = alertText(t, rr.Body.String())
			assert.NotContains(t, rr.Body.String(), form.Get("password"), "the password is not echoed")
			retry := one(t, parseDocument(t, rr.Body.String()), withValue("name", "token"), "the form is shown again with the token")
			assert.Equal(t, token, valueOf(retry, "value"))
			assert.Equal(t, before.PasswordHash, requireAccount(t, h, "bob").PasswordHash)

			ok := submitPassword(h, token, invitedPassword)
			assert.Equal(t, http.StatusSeeOther, ok.Code, "the same link still works")
			loginCookie(t, h, "bob", invitedPassword)
		})
	}
	assert.NotEqual(t, messages["password of 7 bytes"], messages["password of 73 bytes"])
	assert.NotEqual(t, messages["password of 7 bytes"], messages["confirmation differs"])
}

// fake-mailbox case 8
func TestInvite_ResendRevokesTheOldLink(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			old := invite(t, h, "bob", "bob@example.test", "")
			bob := requireAccount(t, h, "bob")

			rr := send(h, http.MethodPost, invitationPath, resendForm(bob.ID), append(options, asAdmin(h))...)

			assertAccepted(t, rr, "resend")
			mails := h.Mailer.Sent()
			require.Len(t, mails, 2)
			assert.Equal(t, "bob@example.test", mails[1].To)
			fresh := h.Mailer.TokenFromLast()
			require.Regexp(t, tokenRe, fresh)
			assert.NotEqual(t, old, fresh)
			assert.Contains(t, mails[1].Body, "http://app.test/set-password?token="+fresh)

			assertLinkRefused(t, openLink(h, old), old, "old link, opened")
			assertLinkRefused(t, submitPassword(h, old, invitedPassword), old, "old link, used")
			assert.Equal(t, http.StatusUnauthorized, login(h, "bob", invitedPassword).Code)
			assert.Equal(t, http.StatusOK, openLink(h, fresh).Code)
			assert.Equal(t, http.StatusSeeOther, submitPassword(h, fresh, invitedPassword).Code)
			loginCookie(t, h, "bob", invitedPassword)
		})
	}
}

// fake-mailbox case 8 and 15: a link sent to an account that has a password and sessions changes the
// password and ends its sessions only.
func TestInvite_ResendOnAnAccountWithAPassword(t *testing.T) {
	h := accountsHarness()
	alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	require.NoError(t, h.AccountRepo.UpdateEmail(t.Context(), alice.ID, "alice@example.test"))
	aliceCookie := loginCookie(t, h, "alice", userPassword)
	elsewhere := loginCookie(t, h, "alice", userPassword)
	other := h.LoginAs(accountdomain.RoleUser, "")
	admin := h.AdminCookie()

	assertAccepted(t, send(h, http.MethodPost, invitationPath, resendForm(alice.ID), asAdmin(h)), "resend")
	token := h.Mailer.TokenFromLast()
	require.Regexp(t, tokenRe, token)
	loginCookie(t, h, "alice", userPassword) // sending the mail locks nothing
	assertSignedIn(t, h, aliceCookie, "before the link is used")

	require.Equal(t, http.StatusSeeOther, submitPassword(h, token, invitedPassword).Code)

	assertSignedOut(t, h, aliceCookie, "session of the account")
	assertSignedOut(t, h, elsewhere, "other session of the account")
	assertSignedIn(t, h, other, "session of another account")
	assertSignedIn(t, h, admin, "session of the admin")
	assert.Equal(t, http.StatusUnauthorized, login(h, "alice", userPassword).Code, "old password")
	loginCookie(t, h, "alice", invitedPassword)
}

func assertRefusedBothWays(t *testing.T, h *testsupport.TestHarness, r appRoute, plainStatuses ...int) {
	t.Helper()
	htmx := send(h, r.method, r.path, r.form, asAdmin(h), asHTMX())
	assertToast(t, htmx, "error")
	plain := send(h, r.method, r.path, r.form, asAdmin(h))
	assert.Contains(t, plainStatuses, plain.Code, "%s: %s", r.name(), plain.Body.String())
	assert.NotEmpty(t, strings.TrimSpace(plain.Body.String()), r.name())
}

// fake-mailbox case 9: resend.
func TestInvite_ResendRefusals(t *testing.T) {
	h := accountsHarness()
	noEmail := h.CreateAccount("plain", userPassword, accountdomain.RoleUser, "")
	before := allAccounts(t, h)

	t.Run("account without email", func(t *testing.T) {
		assertRefusedBothWays(t, h, appRoute{http.MethodPost, invitationPath, resendForm(noEmail.ID)}, http.StatusConflict)
	})
	t.Run("unknown account", func(t *testing.T) {
		assertRefusedBothWays(t, h, appRoute{http.MethodPost, invitationPath, resendForm("no-such-account")}, http.StatusNotFound)
	})
	t.Run("no account id", func(t *testing.T) {
		assertRefusedBothWays(t, h, appRoute{http.MethodPost, invitationPath, resendForm("")}, http.StatusNotFound, http.StatusBadRequest)
	})

	assertNoMail(t, h, "nothing is sent")
	assert.ElementsMatch(t, before, allAccounts(t, h))
}

// fake-mailbox case 9: create.
func TestInvite_CreationRefusals(t *testing.T) {
	cases := []struct {
		name, email string
		status      int
	}{
		{"no at sign", "not-an-email", http.StatusBadRequest},
		{"no domain", "bob@", http.StatusBadRequest},
		{"display name form", "Bob <bob@example.test>", http.StatusBadRequest},
		{"header injection", "bob@example.test\r\nBcc: eve@example.test", http.StatusBadRequest},
		{"too long", strings.Repeat("a", 250) + "@example.test", http.StatusBadRequest},
		{"duplicate", "alice@example.test", http.StatusConflict},
		{"duplicate in another case", "ALICE@Example.TEST", http.StatusConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := accountsHarness()
			invite(t, h, "alice", "alice@example.test", "")
			before := allAccounts(t, h)

			assertRefusedBothWays(t, h, appRoute{http.MethodPost, accountsPath, inviteForm("carol", c.email, "")}, c.status)

			assert.Len(t, h.Mailer.Sent(), 1, "no other mail than alice's")
			assert.ElementsMatch(t, before, allAccounts(t, h), "no account created or changed")
		})
	}
}

// fake-mailbox case 10: no mail server configured.
func TestInvite_WithoutMailer(t *testing.T) {
	newHarness := func() *testsupport.TestHarness {
		h := testsupport.NewTestHarness(testsupport.WithoutMailer())
		knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
		h.GrpcFactory.Err = assert.AnError
		return h
	}

	t.Run("invitation", func(t *testing.T) {
		h := newHarness()
		before := allAccounts(t, h)

		assertRefusedBothWays(t, h, appRoute{http.MethodPost, accountsPath, inviteForm("bob", "bob@example.test", "")}, http.StatusNotImplemented)

		assertNoMail(t, h, "nothing is sent")
		assert.ElementsMatch(t, before, allAccounts(t, h), "an account nobody can open is not left behind")
	})
	t.Run("resend", func(t *testing.T) {
		h := newHarness()
		alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
		require.NoError(t, h.AccountRepo.UpdateEmail(t.Context(), alice.ID, "alice@example.test"))

		assertRefusedBothWays(t, h, appRoute{http.MethodPost, invitationPath, resendForm(alice.ID)}, http.StatusNotImplemented)

		assertNoMail(t, h, "nothing is sent")
	})
	t.Run("a password still creates a user", func(t *testing.T) {
		h := newHarness()

		rr := send(h, http.MethodPost, accountsPath, newUserForm("carol", userPassword, userPassword, ""), asAdmin(h))

		assertAccepted(t, rr, "creation with a password")
		loginCookie(t, h, "carol", userPassword)
	})
}

// fake-mailbox case 10: the mail server fails after the account is created; the admin resends.
func TestInvite_MailFailureKeepsTheAccountAndAllowsAResend(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			h.Mailer.SetError(errors.New("smtp: connection refused"))

			rr := send(h, http.MethodPost, accountsPath, inviteForm("bob", "bob@example.test", "lnd-2"), append(options, asAdmin(h))...)

			if kind == "htmx" {
				assertToast(t, rr, "error")
			} else {
				assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
			}
			assert.NotContains(t, rr.Body.String(), "connection refused", "the cause stays in the logs")
			assertNoMail(t, h, "nothing delivered")
			bob := requireAccount(t, h, "bob")
			assert.Equal(t, accountdomain.Email("bob@example.test"), bob.Email)
			assert.Equal(t, http.StatusUnauthorized, login(h, "bob", "").Code)

			h.Mailer.SetError(nil)
			assertAccepted(t, send(h, http.MethodPost, invitationPath, resendForm(bob.ID), append(options, asAdmin(h))...), "resend")
			token := h.Mailer.TokenFromLast()
			require.Regexp(t, tokenRe, token)
			require.Equal(t, http.StatusSeeOther, submitPassword(h, token, invitedPassword).Code)
			loginCookie(t, h, "bob", invitedPassword)
		})
	}
}

// fake-mailbox case 11
func TestInvite_CreationWithAPasswordIsUnchanged(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			admin := append(options, asAdmin(h))

			assertAccepted(t, send(h, http.MethodPost, accountsPath, newUserForm("carol", userPassword, userPassword, ""), admin...), "password only")
			withEmail := newUserForm("dave", userPassword, userPassword, "")
			withEmail.Set("email", "Dave@Example.test")
			assertAccepted(t, send(h, http.MethodPost, accountsPath, withEmail, admin...), "password and email")

			assertNoMail(t, h, "a password means no invitation")
			loginCookie(t, h, "carol", userPassword)
			loginCookie(t, h, "dave", userPassword)
			assert.Empty(t, requireAccount(t, h, "carol").Email)
			assert.Equal(t, accountdomain.Email("dave@example.test"), requireAccount(t, h, "dave").Email)
		})
	}
}

// fake-mailbox case 11: neither a password nor an email is still refused.
func TestInvite_NeitherPasswordNorEmailIsRefused(t *testing.T) {
	h := accountsHarness()
	before := allAccounts(t, h)

	assertRefusedBothWays(t, h, appRoute{http.MethodPost, accountsPath, inviteForm("bob", "", "")}, http.StatusBadRequest)

	assertNoMail(t, h, "nothing is sent")
	assert.ElementsMatch(t, before, allAccounts(t, h))
}

// fake-mailbox case 21: only the admin invites.
func TestInvite_UsersAreForbidden(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			mallory := h.CreateAccount("mallory", userPassword, accountdomain.RoleUser, "lnd-1")
			require.NoError(t, h.AccountRepo.UpdateEmail(t.Context(), mallory.ID, "mallory@example.test"))
			cookie := loginCookie(t, h, "mallory", userPassword)
			before := allAccounts(t, h)

			for _, r := range []appRoute{
				{http.MethodPost, accountsPath, inviteForm("eve", "eve@example.test", "")},
				{http.MethodPost, invitationPath, resendForm(mallory.ID)},
			} {
				rr := send(h, r.method, r.path, r.form, append(options, withCookies(cookie))...)

				assert.Equal(t, http.StatusForbidden, rr.Code, r.name())
			}
			assertNoMail(t, h, "no mail for a user")
			assert.ElementsMatch(t, before, allAccounts(t, h))
		})
	}
}

// fake-mailbox case 21: the link pages need no session, before the setup is done either.
func TestSetPassword_IsPublic(t *testing.T) {
	for name, h := range map[string]*testsupport.TestHarness{"after the setup": accountsHarness(), "before the setup": freshHarness()} {
		t.Run(name, func(t *testing.T) {
			token := strings.Repeat("c", 64)
			for kind, options := range clientKinds {
				get := send(h, http.MethodGet, setPasswordPath+"?token="+token, nil, options...)
				post := send(h, http.MethodPost, setPasswordPath, setPasswordForm(token, invitedPassword, invitedPassword), options...)

				for _, rr := range []*httptest.ResponseRecorder{get, post} {
					assert.Equal(t, http.StatusBadRequest, rr.Code, kind)
					assert.Empty(t, rr.Header().Get("Location"), kind)
					assert.Empty(t, rr.Header().Get("HX-Redirect"), kind)
				}
			}
		})
	}
}

// fake-mailbox case 21: CSRF covers the public POST, and a refused write does not burn the link.
func TestSetPassword_CrossSitePostIsRefused(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")

	for name, option := range map[string]requestOption{
		"fetch metadata": withHeader("Sec-Fetch-Site", "cross-site"),
		"origin":         withHeader("Origin", "http://evil.test"),
	} {
		rr := send(h, http.MethodPost, setPasswordPath, setPasswordForm(token, invitedPassword, invitedPassword), option)
		assert.Equal(t, http.StatusForbidden, rr.Code, name)
	}

	assert.Equal(t, http.StatusSeeOther, submitPassword(h, token, invitedPassword).Code, "the link is still valid")
}

// fake-mailbox case 17 (invite tokens): anything but the exact token is refused, on both methods.
func TestSetPassword_GarbageTokensAreRefused(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")
	before := requireAccount(t, h, "bob")

	garbage := map[string]string{
		"random":      strings.Repeat("ab", 32),
		"truncated":   token[:63],
		"first half":  token[:32],
		"extended":    token + "0",
		"empty":       "",
		"not hex":     strings.Repeat("zz", 32),
		"very long":   strings.Repeat("a", 10000),
		"with spaces": " " + token,
	}
	for name, candidate := range garbage {
		get := openLink(h, candidate)
		post := submitPassword(h, candidate, invitedPassword)

		assert.Equal(t, http.StatusBadRequest, get.Code, "GET, %s", name)
		assert.Equal(t, http.StatusBadRequest, post.Code, "POST, %s", name)
	}
	missing := send(h, http.MethodGet, setPasswordPath, nil)
	assert.Equal(t, http.StatusBadRequest, missing.Code, "no token at all")
	assert.Equal(t, before.PasswordHash, requireAccount(t, h, "bob").PasswordHash)

	// like the password, the token is read from the body of a POST, not from the address
	inQuery := send(h, http.MethodPost, setPasswordPath+"?token="+token, url.Values{"password": {invitedPassword}, "confirm": {invitedPassword}})
	assert.Equal(t, http.StatusBadRequest, inQuery.Code)
	assert.Equal(t, before.PasswordHash, requireAccount(t, h, "bob").PasswordHash)

	assert.Equal(t, http.StatusSeeOther, submitPassword(h, token, invitedPassword).Code, "the real token still works")
}

// fake-mailbox case 18: two requests with one token, one wins.
func TestSetPassword_ConcurrentUseHasOneWinner(t *testing.T) {
	h := accountsHarness()
	token := invite(t, h, "bob", "bob@example.test", "")

	const attempts = 8
	passwords := make([]string, attempts)
	codes := make([]int, attempts)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range attempts {
		passwords[i] = "Concurrent-Passw0rd-" + string(rune('a'+i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = submitPassword(h, token, passwords[i]).Code
		}()
	}
	close(start)
	wg.Wait()

	winners := 0
	for _, code := range codes {
		switch code {
		case http.StatusSeeOther:
			winners++
		default:
			assert.Equal(t, http.StatusBadRequest, code)
		}
	}
	assert.Equal(t, 1, winners, "exactly one request succeeds")
	working := 0
	for _, password := range passwords {
		if login(h, "bob", password).Code == http.StatusSeeOther {
			working++
		}
	}
	assert.Equal(t, 1, working, "exactly one password was set")
}

func hexOfHash(sum []byte) string { return hex.EncodeToString(sum) }

// fake-mailbox case 22: tokens, passwords and emails are never logged, echoed or put in a redirect,
// and only the hash of a token is stored.
func TestInvite_SecretsNeverEchoedNorLogged(t *testing.T) {
	const (
		email      = "carol@example.test"
		goodPw     = "G00d-S3cret-Value"
		shortPw    = "Sh0rt"
		mismatchPw = "M1smatch-S3cret-Value"
	)
	h := accountsHarness()

	type exchange struct {
		name             string
		rr               *httptest.ResponseRecorder
		tokenOK, emailOK bool
	}
	var exchanges []exchange
	var first, second string
	output := captureOutput(t, func() {
		call := func(name string, tokenOK, emailOK bool, rr *httptest.ResponseRecorder) {
			exchanges = append(exchanges, exchange{name, rr, tokenOK, emailOK})
		}
		admin := asAdmin(h)
		call("invite", false, true, send(h, http.MethodPost, accountsPath, inviteForm("carol", email, ""), admin))
		first = h.Mailer.TokenFromLast()
		call("duplicate email", false, true, send(h, http.MethodPost, accountsPath, inviteForm("dave", strings.ToUpper(email), ""), admin))
		call("open", true, false, openLink(h, first))
		call("short password", true, false, send(h, http.MethodPost, setPasswordPath, setPasswordForm(first, shortPw, shortPw)))
		call("mismatch", true, false, send(h, http.MethodPost, setPasswordPath, setPasswordForm(first, mismatchPw, goodPw)))
		call("set", false, false, submitPassword(h, first, goodPw))
		call("reuse", false, false, submitPassword(h, first, goodPw))
		call("open the used link", false, false, openLink(h, first))
		call("garbage", false, false, openLink(h, strings.Repeat("e", 64)))
		carol := requireAccount(t, h, "carol")
		call("resend", false, true, send(h, http.MethodPost, invitationPath, resendForm(carol.ID), admin))
		second = h.Mailer.TokenFromLast()
		call("open the new link", true, false, openLink(h, second))
		call("list", false, true, send(h, http.MethodGet, accountsPath, nil, admin, asHTMX()))
	})

	require.Regexp(t, tokenRe, first)
	require.Regexp(t, tokenRe, second)
	tokens := []string{first, second}
	passwords := []string{goodPw, shortPw, mismatchPw}
	for _, secret := range append(append([]string{}, tokens...), append(passwords, email)...) {
		assert.NotContains(t, strings.ToLower(output), strings.ToLower(secret), "logged")
	}
	for _, e := range exchanges {
		body := e.rr.Body.String()
		headers := ""
		for name, values := range e.rr.Header() {
			headers += name + ": " + strings.Join(values, " ") + "\n"
		}
		for _, token := range tokens {
			assert.NotContains(t, headers, token, "header of %q", e.name)
			if !e.tokenOK {
				assert.NotContains(t, body, token, "body of %q", e.name)
			}
		}
		for _, password := range passwords {
			assert.NotContains(t, headers, password, "header of %q", e.name)
			assert.NotContains(t, body, password, "body of %q", e.name)
		}
		assert.NotContains(t, strings.ToLower(headers), email, "header of %q", e.name)
		if !e.emailOK {
			assert.NotContains(t, strings.ToLower(body), email, "body of %q", e.name)
		}
	}

	rows := h.TokenRepo.All()
	require.NotEmpty(t, rows)
	for _, row := range rows {
		assert.Len(t, row.Hash, sha256.Size)
		matches := false
		for _, token := range tokens {
			assert.False(t, bytes.Contains(row.Hash, []byte(token)), "the plain token is not stored")
			assert.NotEqual(t, token, hexOfHash(row.Hash), "the plain token is not stored")
			sum := sha256.Sum256([]byte(token))
			matches = matches || bytes.Equal(row.Hash, sum[:])
		}
		assert.True(t, matches, "a row holds the SHA-256 of a token")
	}
}

// htmxValues is what htmx sends for the element: the fields of its form, its own fields and hx-vals.
func htmxValues(t *testing.T, n *html.Node) url.Values {
	t.Helper()
	values := url.Values{}
	add := func(root *html.Node) {
		for _, in := range elementsWhere(root, func(x *html.Node) bool {
			return (x.Data == "input" || x.Data == "select") && valueOf(x, "name") != ""
		}) {
			values.Set(valueOf(in, "name"), valueOf(in, "value"))
		}
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Data == "form" {
			add(p)
			break
		}
	}
	add(n)
	if raw := valueOf(n, "hx-vals"); raw != "" {
		var extra map[string]string
		require.NoError(t, json.Unmarshal([]byte(raw), &extra))
		for k, v := range extra {
			values.Set(k, v)
		}
	}
	return values
}

// rowOf returns the table row of the user.
func userRowOf(t *testing.T, root *html.Node, username string) *html.Node {
	t.Helper()
	for _, tr := range elementsWhere(root, withTag("tr")) {
		for _, th := range elementsWhere(tr, withValue("scope", "row")) {
			if strings.TrimSpace(textOf(th)) == username {
				return tr
			}
		}
	}
	require.FailNow(t, "no row", "no table row for %q", username)
	return nil
}

// fake-mailbox case 23: the HTML contract of the users page.
func TestAdminUsersPage_EmailAndResend(t *testing.T) {
	h := accountsHarness()
	invite(t, h, "bob", "bob@example.test", "lnd-1")
	h.CreateAccount("carol", userPassword, accountdomain.RoleUser, "")

	list := send(h, http.MethodGet, accountsPath, nil, asAdmin(h), asHTMX())
	require.Equal(t, http.StatusOK, list.Code)
	doc := parseHTML(t, list.Body.String())

	var columns []string
	for _, th := range elementsWhere(doc, withValue("scope", "col")) {
		columns = append(columns, strings.ToLower(strings.TrimSpace(textOf(th))))
	}
	assert.Contains(t, columns, "email")

	bob := requireAccount(t, h, "bob")
	bobRow := userRowOf(t, doc, "bob")
	assert.Contains(t, textOf(bobRow), "bob@example.test")
	resend := elementsWhere(bobRow, withValue("hx-post", invitationPath))
	require.Len(t, resend, 1, "a resend control for a user with an email")
	assert.Equal(t, bob.ID, htmxValues(t, resend[0]).Get("accountId"))
	for _, username := range []string{"carol", testsupport.AdminUsername} {
		assert.Empty(t, elementsWhere(userRowOf(t, doc, username), withValue("hx-post", invitationPath)), "no resend for %s, who has no email", username)
	}
	assert.Len(t, elementsWhere(doc, withValue("hx-post", invitationPath)), 1)

	create := one(t, doc, withValue("hx-post", accountsPath), "create form")
	assertFields(t, create, []string{"username", "email", "password", "confirm", "nodeId"}, "password", "confirm")
	for _, name := range []string{"password", "confirm"} {
		_, required := attribute(one(t, create, withValue("name", name), name), "required")
		assert.False(t, required, "%s is optional when an email is given", name)
	}
	assertEveryFieldHasALabel(t, doc)

	// the control works: it sends the invitation again
	sent := len(h.Mailer.Sent())
	rr := send(h, http.MethodPost, invitationPath, htmxValues(t, resend[0]), asAdmin(h), asHTMX())
	assertToast(t, rr, "success")
	assert.Len(t, h.Mailer.Sent(), sent+1)
}
