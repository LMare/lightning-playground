package integration

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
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

// fake-mailbox, slice C: forgotten password, reset links, and the email of the own account.

const (
	forgotPath = "/forgot"
	emailPath  = "/api/v1/auth/email"

	aliceEmail    = "alice@example.test"
	resetPassword = "R3set-Passw0rd-of-alice"
)

func forgotForm(email string) url.Values { return url.Values{"email": {email}} }

func emailForm(current, email string) url.Values {
	return url.Values{"currentPassword": {current}, "email": {email}}
}

func requestReset(h *testsupport.TestHarness, email string, options ...requestOption) *httptest.ResponseRecorder {
	return send(h, http.MethodPost, forgotPath, forgotForm(email), options...)
}

// userWithEmail creates a user with a password and an email (set by the admin, as an invitation does).
func userWithEmail(t *testing.T, h *testsupport.TestHarness, username, email string) accountdomain.Account {
	t.Helper()
	account := h.CreateAccount(username, userPassword, accountdomain.RoleUser, "")
	require.NoError(t, h.AccountRepo.UpdateEmail(t.Context(), account.ID, accountdomain.Email(email)))
	return account
}

// resetLink asks for a reset and returns the token of the mail sent.
func resetLink(t *testing.T, h *testsupport.TestHarness, email string) string {
	t.Helper()
	before := len(h.Mailer.Sent())
	rr := requestReset(h, email)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Len(t, h.Mailer.Sent(), before+1, "one mail per request of a known email")
	token := h.Mailer.TokenFromLast()
	require.Regexp(t, tokenRe, token)
	return token
}

// answer is what a client sees of a response, minus the value of the cookies (a browser id is
// random by design) and the name of the page elements it cannot know.
type answer struct {
	status  int
	body    string
	headers http.Header
	cookies []string
}

func answerOf(rr *httptest.ResponseRecorder) answer {
	headers := rr.Header().Clone()
	headers.Del("Set-Cookie")
	var cookies []string
	for _, c := range rr.Result().Cookies() {
		cookies = append(cookies, c.Name)
	}
	sort.Strings(cookies)
	return answer{rr.Code, rr.Body.String(), headers, cookies}
}

// fake-mailbox case 12 and 20 (the email is set by the user, then used): the whole reset.
func TestReset_KnownEmailGetsALinkThatWorksOnce(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	cookie := loginCookie(t, h, "alice", userPassword)
	assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(userPassword, aliceEmail), withCookies(cookie), asHTMX()), "own email")

	rr := requestReset(h, aliceEmail)

	require.Equal(t, http.StatusOK, rr.Code)
	mails := h.Mailer.Sent()
	require.Len(t, mails, 1)
	assert.Equal(t, aliceEmail, mails[0].To)
	assert.NotEmpty(t, strings.TrimSpace(mails[0].Subject))
	token := h.Mailer.TokenFromLast()
	require.Regexp(t, tokenRe, token)
	assert.Contains(t, mails[0].Body, "http://app.test/set-password?token="+token, "link built from APP_BASE_URL")
	assert.NotContains(t, mails[0].Body, userPassword, "no password in the mail")

	page := openLink(h, token)
	require.Equal(t, http.StatusOK, page.Code)
	assert.Equal(t, token, valueOf(one(t, parseDocument(t, page.Body.String()), withValue("name", "token"), "token field"), "value"))

	done := submitPassword(h, token, resetPassword)
	assert.Equal(t, http.StatusSeeOther, done.Code)
	assert.NotContains(t, done.Header().Get("Location"), token)
	assert.Nil(t, cookieNamed(done, authCookie), "no session is opened: the user signs in")
	assert.Equal(t, http.StatusUnauthorized, login(h, "alice", userPassword).Code, "old password")
	fresh := loginCookie(t, h, "alice", resetPassword)
	assert.Equal(t, []string{"lnd-1"}, listedNodes(t, send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(fresh))), "the node is kept")

	assertLinkRefused(t, submitPassword(h, token, "An0ther-Passw0rd"), token, "second use")
	assertLinkRefused(t, openLink(h, token), token, "opening a used link")
	assert.Equal(t, http.StatusUnauthorized, login(h, "alice", "An0ther-Passw0rd").Code)
	loginCookie(t, h, "alice", resetPassword)
}

// fake-mailbox case 12: the address is normalised like everywhere else.
func TestReset_EmailIsMatchedWithoutCaseAndSpaces(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)

	rr := requestReset(h, "  Alice@Example.TEST ")

	assert.Equal(t, http.StatusOK, rr.Code)
	require.Len(t, h.Mailer.Sent(), 1)
	assert.Equal(t, aliceEmail, h.Mailer.Last().To)
}

// fake-mailbox case 13: nothing tells a client whether the address belongs to an account.
func TestForgot_AnswerIsTheSameWhateverTheEmail(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	h.CreateAccount("plain", userPassword, accountdomain.RoleUser, "") // no email at all

	baseline := answerOf(requestReset(h, "ghost@example.test"))
	require.Equal(t, http.StatusOK, baseline.status)
	require.NotEmpty(t, baseline.body)
	assertNoMail(t, h, "unknown email: no mail")

	for name, email := range map[string]string{
		"another unknown":   "nobody@example.test",
		"username":          "plain",
		"no at sign":        "not-an-email",
		"no domain":         "alice@",
		"display name form": "Alice <alice@example.test>",
		"header injection":  "alice@example.test\r\nBcc: eve@example.test",
		"too long":          strings.Repeat("a", 300) + "@example.test",
		"empty":             "",
		"blank":             "   ",
	} {
		rr := requestReset(h, email)

		assert.Equal(t, baseline, answerOf(rr), name)
	}
	assertNoMail(t, h, "no mail for an address that is unknown or malformed")

	known := requestReset(h, aliceEmail)
	assert.Equal(t, baseline, answerOf(known), "a known email")
	assert.Len(t, h.Mailer.Sent(), 1, "a known email gets its mail")
}

// fake-mailbox case 13: a mail server that fails does not show either, and a later request works.
func TestForgot_MailerFailureLooksLikeSuccess(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	baseline := answerOf(requestReset(h, "ghost@example.test"))
	h.Mailer.SetError(errors.New("smtp: connection refused"))

	rr := requestReset(h, aliceEmail)

	assert.Equal(t, baseline, answerOf(rr))
	assert.NotContains(t, rr.Body.String(), "connection refused")
	assertNoMail(t, h, "nothing delivered")

	h.Mailer.SetError(nil)
	token := resetLink(t, h, aliceEmail)
	assert.Equal(t, http.StatusSeeOther, submitPassword(h, token, resetPassword).Code)
}

// fake-mailbox case 13: with no mail server configured the answer is still the same.
func TestForgot_WithoutMailerAnswersTheSame(t *testing.T) {
	configured := accountsHarness()
	userWithEmail(t, configured, "alice", aliceEmail)
	baseline := answerOf(requestReset(configured, "ghost@example.test"))

	h := testsupport.NewTestHarness(testsupport.WithoutMailer())
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	userWithEmail(t, h, "alice", aliceEmail)

	assert.Equal(t, baseline, answerOf(requestReset(h, aliceEmail)))
	assert.Equal(t, baseline, answerOf(requestReset(h, "ghost@example.test")))
	assert.Empty(t, h.TokenRepo.All(), "no link is issued when it cannot be mailed")
}

// fake-mailbox case 14: a reset link lives one hour.
func TestReset_LinkExpiresAfterAnHour(t *testing.T) {
	for name, tc := range map[string]struct {
		after   time.Duration
		accepts bool
	}{
		"one second before the end": {accountdomain.ResetTTL - time.Second, true},
		"one second after the end":  {accountdomain.ResetTTL + time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := accountsHarness()
			userWithEmail(t, h, "alice", aliceEmail)
			token := resetLink(t, h, aliceEmail)
			h.Clock.Advance(tc.after)

			page := openLink(h, token)
			rr := submitPassword(h, token, resetPassword)

			if tc.accepts {
				assert.Equal(t, http.StatusOK, page.Code)
				assert.Equal(t, http.StatusSeeOther, rr.Code)
				loginCookie(t, h, "alice", resetPassword)
				return
			}
			assertLinkRefused(t, page, token, "opening an expired link")
			assertLinkRefused(t, rr, token, "using an expired link")
			loginCookie(t, h, "alice", userPassword)
		})
	}
}

// fake-mailbox case 15: using the link ends every session of that account, and only those.
func TestReset_EndsEverySessionOfTheAccountOnly(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	userWithEmail(t, h, "bob", "bob@example.test")
	here := loginCookie(t, h, "alice", userPassword)
	elsewhere := loginCookie(t, h, "alice", userPassword)
	bob := loginCookie(t, h, "bob", userPassword)
	admin := h.AdminCookie()

	token := resetLink(t, h, aliceEmail)
	assertSignedIn(t, h, here, "asking for a link ends nothing")
	assertSignedIn(t, h, elsewhere, "asking for a link ends nothing")

	require.Equal(t, http.StatusSeeOther, submitPassword(h, token, resetPassword).Code)

	assertSignedOut(t, h, here, "a session of the account")
	assertSignedOut(t, h, elsewhere, "another session of the account")
	assertSignedIn(t, h, bob, "session of another account")
	assertSignedIn(t, h, admin, "session of the admin")
}

// fake-mailbox case 16: only the latest link of an account works, the links of others stay.
func TestReset_NewRequestRevokesThePreviousLink(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	userWithEmail(t, h, "bob", "bob@example.test")
	first := resetLink(t, h, aliceEmail)
	bobs := resetLink(t, h, "bob@example.test")

	second := resetLink(t, h, aliceEmail)

	assert.NotEqual(t, first, second)
	assertLinkRefused(t, openLink(h, first), first, "old link, opened")
	assertLinkRefused(t, submitPassword(h, first, resetPassword), first, "old link, used")
	loginCookie(t, h, "alice", userPassword)
	assert.Equal(t, http.StatusOK, openLink(h, bobs).Code, "the link of another account stays")
	assert.Equal(t, http.StatusSeeOther, submitPassword(h, second, resetPassword).Code)
	loginCookie(t, h, "alice", resetPassword)
}

// fake-mailbox case 17: a link is known by its own hash. Invitation and reset links of one account
// live side by side, and anything else (random, truncated, extended) is refused on both methods.
func TestReset_LinksAreIndependentAndGarbageIsRefused(t *testing.T) {
	h := accountsHarness()
	alice := userWithEmail(t, h, "alice", aliceEmail)
	assertAccepted(t, send(h, http.MethodPost, invitationPath, resendForm(alice.ID), asAdmin(h)), "resend")
	inviteToken := h.Mailer.TokenFromLast()

	reset := resetLink(t, h, aliceEmail)

	require.NotEqual(t, inviteToken, reset)
	assert.Equal(t, http.StatusOK, openLink(h, inviteToken).Code, "a reset request does not revoke the invitation")
	assertAccepted(t, send(h, http.MethodPost, invitationPath, resendForm(alice.ID), asAdmin(h)), "second resend")
	assert.Equal(t, http.StatusOK, openLink(h, reset).Code, "a new invitation does not revoke the reset link")

	before := requireAccount(t, h, "alice")
	for name, candidate := range map[string]string{
		"random":    strings.Repeat("ab", 32),
		"truncated": reset[:63],
		"extended":  reset + "0",
		"empty":     "",
		"not hex":   strings.Repeat("zz", 32),
		"reversed":  reverse(reset),
	} {
		assert.Equal(t, http.StatusBadRequest, openLink(h, candidate).Code, "GET, %s", name)
		assert.Equal(t, http.StatusBadRequest, submitPassword(h, candidate, resetPassword).Code, "POST, %s", name)
	}
	assert.Equal(t, before.PasswordHash, requireAccount(t, h, "alice").PasswordHash)
	assert.Equal(t, http.StatusSeeOther, submitPassword(h, reset, resetPassword).Code, "the real link still works")
}

func reverse(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

// fake-mailbox case 18: two requests with one reset link, one wins.
func TestReset_ConcurrentUseHasOneWinner(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	token := resetLink(t, h, aliceEmail)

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
		if code == http.StatusSeeOther {
			winners++
		} else {
			assert.Equal(t, http.StatusBadRequest, code)
		}
	}
	assert.Equal(t, 1, winners, "exactly one request succeeds")
	working := 0
	for _, password := range passwords {
		if login(h, "alice", password).Code == http.StatusSeeOther {
			working++
		}
	}
	assert.Equal(t, 1, working, "exactly one password was set")
}

// fake-mailbox case 19: the admin resets through an email too, once they have set one.
func TestReset_AdminWithAnEmail(t *testing.T) {
	h := accountsHarness()
	cookie := h.AdminCookie()
	adminHash := requireAccount(t, h, testsupport.AdminUsername).PasswordHash

	assertNoMail(t, h, "no email yet")
	assert.Equal(t, answerOf(requestReset(h, "ghost@example.test")), answerOf(requestReset(h, "admin@example.test")), "an admin without email cannot be reset")
	assertNoMail(t, h, "no email yet")

	assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(testsupport.AdminPassword, "admin@example.test"), withCookies(cookie)), "admin email")
	token := resetLink(t, h, "admin@example.test")
	require.Equal(t, http.StatusSeeOther, submitPassword(h, token, resetPassword).Code)

	assert.NotEqual(t, adminHash, requireAccount(t, h, testsupport.AdminUsername).PasswordHash)
	assert.Equal(t, http.StatusUnauthorized, login(h, testsupport.AdminUsername, testsupport.AdminPassword).Code)
	loginCookie(t, h, testsupport.AdminUsername, resetPassword)
	assertSignedOut(t, h, cookie, "the admin session of before")
}

// fake-mailbox case 19: a user who has no email gets nothing, and the answer does not say so.
func TestReset_UserWithoutEmailCannotBeReset(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("plain", userPassword, accountdomain.RoleUser, "")
	baseline := answerOf(requestReset(h, "ghost@example.test"))

	for _, email := range []string{"plain", "plain@example.test", ""} {
		assert.Equal(t, baseline, answerOf(requestReset(h, email)), email)
	}

	assertNoMail(t, h, "nothing to send to")
	assert.Empty(t, h.TokenRepo.All(), "no link issued")
}

// fake-mailbox case 21: the pages need no session, before the setup either, and are not
// redirected to /setup.
func TestForgot_IsPublic(t *testing.T) {
	for name, h := range map[string]*testsupport.TestHarness{"after the setup": accountsHarness(), "before the setup": freshHarness()} {
		t.Run(name, func(t *testing.T) {
			for kind, options := range clientKinds {
				get := send(h, http.MethodGet, forgotPath, nil, options...)
				post := requestReset(h, "ghost@example.test", options...)

				for _, rr := range []*httptest.ResponseRecorder{get, post} {
					assert.Equal(t, http.StatusOK, rr.Code, kind)
					assert.Contains(t, rr.Header().Get("Content-Type"), "text/html", kind)
					assert.Empty(t, rr.Header().Get("Location"), kind)
					assert.Empty(t, rr.Header().Get("HX-Redirect"), kind)
				}
			}
			assertNoMail(t, h, "nobody has that email")
		})
	}
}

// fake-mailbox case 23: the HTML contract of the form.
func TestForgotPage_Form(t *testing.T) {
	h := accountsHarness()

	rr := send(h, http.MethodGet, forgotPath, nil)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	doc := parseDocument(t, rr.Body.String())
	form := plainForm(t, doc, forgotPath)
	assertFields(t, form, []string{"email"})
	assertEveryFieldHasALabel(t, form)
	assertLoadsAnonymously(t, h, rr.Body.String())

	// the answer is a page of the same kind, with nothing that depends on the address
	answered := requestReset(h, "someone@example.test")
	require.Equal(t, http.StatusOK, answered.Code)
	assert.NotContains(t, strings.ToLower(answered.Body.String()), "someone@example.test", "the address is not echoed")
}

// fake-mailbox case 21: CSRF covers the public POST.
func TestForgot_CrossSitePostIsRefused(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)

	for name, option := range map[string]requestOption{
		"fetch metadata": withHeader("Sec-Fetch-Site", "cross-site"),
		"origin":         withHeader("Origin", "http://evil.test"),
	} {
		assert.Equal(t, http.StatusForbidden, requestReset(h, aliceEmail, option).Code, name)
	}

	assertNoMail(t, h, "a refused request sends nothing")
}

// fake-mailbox case 23: the login page leads to the forgot page, and every link of both resolves.
func TestLoginPage_LinksToForgotPassword(t *testing.T) {
	h := accountsHarness()
	loginPage := send(h, http.MethodGet, loginPath, nil)
	require.Equal(t, http.StatusOK, loginPage.Code)

	hrefs := func(body string) []string {
		var out []string
		for _, a := range elementsWhere(parseDocument(t, body), withTag("a")) {
			out = append(out, valueOf(a, "href"))
		}
		return out
	}

	assert.Contains(t, hrefs(loginPage.Body.String()), forgotPath, "a link to the forgot page")
	for _, page := range []string{loginPath, forgotPath} {
		body := send(h, http.MethodGet, page, nil).Body.String()
		for _, href := range hrefs(body) {
			if !strings.HasPrefix(href, "/") || strings.HasPrefix(href, "//") {
				continue
			}
			rr := send(h, http.MethodGet, href, nil)
			assert.Equal(t, http.StatusOK, rr.Code, "%s links %s", page, href)
		}
	}
}

// fake-mailbox case 20: the own email, set with the current password.
func TestEmail_SetWithTheCurrentPassword(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
			bob := h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "lnd-2")
			cookie := loginCookie(t, h, "alice", userPassword)
			form := emailForm(userPassword, " Alice@Example.TEST ")
			form.Set("accountId", bob.ID) // only the own account can change
			form.Set("username", "bob")

			rr := send(h, http.MethodPost, emailPath, form, append(options, withCookies(cookie))...)

			assertAccepted(t, rr, "own email")
			assert.NotContains(t, rr.Body.String(), userPassword)
			assert.Equal(t, accountdomain.Email(aliceEmail), requireAccount(t, h, "alice").Email, "normalised")
			assert.Empty(t, requireAccount(t, h, "bob").Email, "another account is never changed")
			assert.Equal(t, alice.PasswordHash, requireAccount(t, h, "alice").PasswordHash, "the password is not changed")
			assertSignedIn(t, h, cookie, "the session stays")

			// the same address again is not "taken" by oneself, and another one replaces it
			assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(userPassword, aliceEmail), append(options, withCookies(cookie))...), "same email")
			assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(userPassword, "alice2@example.test"), append(options, withCookies(cookie))...), "other email")
			assert.Equal(t, accountdomain.Email("alice2@example.test"), requireAccount(t, h, "alice").Email)
			requestReset(h, aliceEmail)
			assertNoMail(t, h, "the former address no longer leads to the account")
			resetLink(t, h, "alice2@example.test")
		})
	}
}

// fake-mailbox case 20: a wrong password, a taken or malformed address change nothing.
func TestEmail_Refusals(t *testing.T) {
	cases := []struct {
		name          string
		current, mail string
		plainStatus   int // 0: any 4xx
	}{
		{"wrong password", "not-the-password", "fresh@example.test", 0},
		{"wrong password, clearing", "not-the-password", "", 0},
		{"empty password", "", "fresh@example.test", 0},
		{"taken", userPassword, "bob@example.test", http.StatusConflict},
		{"taken in another case", userPassword, "BOB@Example.TEST", http.StatusConflict},
		{"no at sign", userPassword, "not-an-email", http.StatusBadRequest},
		{"display name form", userPassword, "Alice <fresh@example.test>", http.StatusBadRequest},
		{"header injection", userPassword, "fresh@example.test\r\nBcc: eve@example.test", http.StatusBadRequest},
		{"too long", userPassword, strings.Repeat("a", 250) + "@example.test", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := accountsHarness()
			userWithEmail(t, h, "alice", aliceEmail)
			userWithEmail(t, h, "bob", "bob@example.test")
			cookie := loginCookie(t, h, "alice", userPassword)
			before := allAccounts(t, h)

			assertRejected(t, h, appRoute{http.MethodPost, emailPath, emailForm(c.current, c.mail)}, cookie)
			if c.plainStatus != 0 {
				plain := send(h, http.MethodPost, emailPath, emailForm(c.current, c.mail), withCookies(cookie))
				assert.Equal(t, c.plainStatus, plain.Code)
			}

			assert.ElementsMatch(t, before, allAccounts(t, h), "nothing changed")
			assertNoMail(t, h, "no mail")
		})
	}
}

// fake-mailbox case 20: an empty address clears the email, and the account can no longer be reset.
func TestEmail_EmptyClears(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			userWithEmail(t, h, "alice", aliceEmail)
			cookie := loginCookie(t, h, "alice", userPassword)

			rr := send(h, http.MethodPost, emailPath, emailForm(userPassword, ""), append(options, withCookies(cookie))...)

			assertAccepted(t, rr, "clearing the email")
			assert.Empty(t, requireAccount(t, h, "alice").Email)
			requestReset(h, aliceEmail)
			assertNoMail(t, h, "no email, no reset")
		})
	}
}

// fake-mailbox case 20 (security): like the other passwords, the current one is read from the body.
func TestEmail_PasswordInTheQueryStringIsIgnored(t *testing.T) {
	h := accountsHarness()
	userWithEmail(t, h, "alice", aliceEmail)
	cookie := loginCookie(t, h, "alice", userPassword)
	before := requireAccount(t, h, "alice")

	rr := send(h, http.MethodPost, emailPath+"?"+emailForm(userPassword, "fresh@example.test").Encode(), url.Values{}, withCookies(cookie))

	assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
	assert.Equal(t, before, requireAccount(t, h, "alice"))
}

// fake-mailbox case 21: the email can be set by any signed-in account, the unauthenticated are in the
// route table (401 JSON, HX-Redirect, 503 before the setup).
func TestEmail_AnyAccountCanSetItsOwn(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	alice := loginCookie(t, h, "alice", userPassword)

	assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(testsupport.AdminPassword, "admin@example.test"), withCookies(h.AdminCookie())), "admin")
	assertAccepted(t, send(h, http.MethodPost, emailPath, emailForm(userPassword, aliceEmail), withCookies(alice)), "user")

	assert.Equal(t, accountdomain.Email("admin@example.test"), requireAccount(t, h, testsupport.AdminUsername).Email)
	assert.Equal(t, accountdomain.Email(aliceEmail), requireAccount(t, h, "alice").Email)
}

// fake-mailbox case 23: the HTML contract of the email form of the /account page.
func TestAccountPage_EmailForm(t *testing.T) {
	h := accountsHarness()
	for name, cookie := range map[string]*http.Cookie{
		"admin":               h.AdminCookie(),
		"user without a node": h.LoginAs(accountdomain.RoleUser, ""),
	} {
		t.Run(name, func(t *testing.T) {
			full := send(h, http.MethodGet, accountPath, nil, withCookies(cookie))
			fragment := send(h, http.MethodGet, accountPath, nil, withCookies(cookie), asHTMX())
			require.Equal(t, http.StatusOK, full.Code)
			require.Equal(t, http.StatusOK, fragment.Code)

			for _, doc := range []*html.Node{parseDocument(t, full.Body.String()), parseHTML(t, fragment.Body.String())} {
				form := one(t, doc, withValue("hx-post", emailPath), "email form")
				assert.Equal(t, "form", form.Data)
				assertFields(t, form, []string{"currentPassword", "email"}, "currentPassword")
				assertEveryFieldHasALabel(t, form)
				assert.NotEqual(t, valueOf(one(t, form, withValue("name", "email"), "email"), "id"),
					valueOf(one(t, form, withValue("name", "currentPassword"), "current password"), "id"))
			}
			assertEveryFieldHasALabel(t, parseDocument(t, full.Body.String()))
		})
	}
}

// fake-mailbox case 23: the form really sets the email, for the account of the session.
func TestAccountPage_EmailFormWorks(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	cookie := loginCookie(t, h, "alice", userPassword)
	page := send(h, http.MethodGet, accountPath, nil, withCookies(cookie), asHTMX())
	form := one(t, parseHTML(t, page.Body.String()), withValue("hx-post", emailPath), "email form")
	values := htmxValues(t, form)
	values.Set("currentPassword", userPassword)
	values.Set("email", aliceEmail)

	rr := send(h, http.MethodPost, emailPath, values, withCookies(cookie), asHTMX())

	assertToast(t, rr, "success")
	assert.Equal(t, accountdomain.Email(aliceEmail), requireAccount(t, h, "alice").Email)
}

// fake-mailbox case 22: no token, password or email in a body, a log line or a redirect; the stored
// token is a hash.
func TestReset_SecretsNeverEchoedNorLogged(t *testing.T) {
	const (
		email     = "carol@example.test"
		unknown   = "ghost-user@example.test"
		wrongPw   = "Wr0ng-S3cret-Value"
		shortPw   = "Sh0rt"
		goodPw    = "G00d-S3cret-Value"
		mismatchA = "M1smatch-S3cret-A"
	)
	h := accountsHarness()
	h.CreateAccount("carol", userPassword, accountdomain.RoleUser, "")
	cookie := loginCookie(t, h, "carol", userPassword)

	type exchange struct {
		name    string
		rr      *httptest.ResponseRecorder
		tokenOK bool
	}
	var exchanges []exchange
	var first, second string
	output := captureOutput(t, func() {
		call := func(name string, tokenOK bool, rr *httptest.ResponseRecorder) {
			exchanges = append(exchanges, exchange{name, rr, tokenOK})
		}
		call("wrong password", false, send(h, http.MethodPost, emailPath, emailForm(wrongPw, email), withCookies(cookie), asHTMX()))
		call("own email", false, send(h, http.MethodPost, emailPath, emailForm(userPassword, email), withCookies(cookie), asHTMX()))
		call("own email, plain", false, send(h, http.MethodPost, emailPath, emailForm(userPassword, email), withCookies(cookie)))
		call("unknown email", false, requestReset(h, unknown))
		call("malformed email", false, requestReset(h, "not-an-email"))
		call("known email", false, requestReset(h, email))
		first = h.Mailer.TokenFromLast()
		call("open", true, openLink(h, first))
		call("short password", true, send(h, http.MethodPost, setPasswordPath, setPasswordForm(first, shortPw, shortPw)))
		call("mismatch", true, send(h, http.MethodPost, setPasswordPath, setPasswordForm(first, mismatchA, goodPw)))
		call("set", false, submitPassword(h, first, goodPw))
		call("reuse", false, submitPassword(h, first, goodPw))
		call("open the used link", false, openLink(h, first))
		h.Mailer.SetError(errors.New("smtp: connection refused"))
		call("mailer failure", false, requestReset(h, email))
		h.Mailer.SetError(nil)
		call("again", false, requestReset(h, email))
		second = h.Mailer.TokenFromLast()
		call("open the new link", true, openLink(h, second))
	})

	require.Regexp(t, tokenRe, first)
	require.Regexp(t, tokenRe, second)
	tokens := []string{first, second}
	passwords := []string{goodPw, shortPw, mismatchA, wrongPw, userPassword}
	secrets := append(append([]string{}, tokens...), passwords...)
	for _, secret := range append(secrets, email, unknown) {
		assert.NotContains(t, strings.ToLower(output), strings.ToLower(secret), "logged")
	}
	for _, e := range exchanges {
		body := strings.ToLower(e.rr.Body.String())
		headers := ""
		for name, values := range e.rr.Header() {
			headers += name + ": " + strings.Join(values, " ") + "\n"
		}
		headers = strings.ToLower(headers)
		for _, token := range tokens {
			assert.NotContains(t, headers, token, "header of %q", e.name)
			if !e.tokenOK {
				assert.NotContains(t, body, token, "body of %q", e.name)
			}
		}
		for _, password := range passwords {
			assert.NotContains(t, headers, strings.ToLower(password), "header of %q", e.name)
			assert.NotContains(t, body, strings.ToLower(password), "body of %q", e.name)
		}
		for _, address := range []string{email, unknown} {
			assert.NotContains(t, headers, address, "header of %q", e.name)
			assert.NotContains(t, body, address, "body of %q", e.name)
		}
	}

	rows := h.TokenRepo.All()
	require.NotEmpty(t, rows)
	for _, row := range rows {
		assert.Len(t, row.Hash, sha256.Size)
		matches := false
		for _, token := range tokens {
			assert.NotEqual(t, token, hexOfHash(row.Hash), "the plain token is not stored")
			sum := sha256.Sum256([]byte(token))
			matches = matches || string(row.Hash) == string(sum[:])
		}
		assert.True(t, matches, "a row holds the SHA-256 of a token")
	}
}
