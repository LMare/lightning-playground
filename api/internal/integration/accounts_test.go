package integration

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/net/html"
)

// accountsHarness has three nodes: lnd-0 (the admin's), lnd-1 and lnd-2 (free). No node answers.
func accountsHarness() *testsupport.TestHarness {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	h.GrpcFactory.Err = assert.AnError
	return h
}

func newUserForm(username, password, confirm, nodeID string) url.Values {
	return url.Values{"username": {username}, "password": {password}, "confirm": {confirm}, "nodeId": {nodeID}}
}

func assignForm(accountID, nodeID string) url.Values {
	return url.Values{"accountId": {accountID}, "nodeId": {nodeID}}
}

// assertAccepted checks a successful admin or account action.
func assertAccepted(t *testing.T, rr *httptest.ResponseRecorder, msg string) {
	t.Helper()
	assert.Less(t, rr.Code, http.StatusMultipleChoices, "%s: %s", msg, rr.Body.String())
	assert.NotContains(t, rr.Body.String(), "❌", msg)
}

// assertRejected sends the action both ways: an error toast for htmx, a 4xx otherwise. It returns
// the text of the toast.
func assertRejected(t *testing.T, h *testsupport.TestHarness, r appRoute, cookie *http.Cookie) string {
	t.Helper()
	htmx := send(h, r.method, r.path, r.form, withCookies(cookie), asHTMX())
	toast := assertToast(t, htmx, "error")

	plain := send(h, r.method, r.path, r.form, withCookies(cookie))
	assert.GreaterOrEqual(t, plain.Code, http.StatusBadRequest, r.name())
	assert.Less(t, plain.Code, http.StatusInternalServerError, r.name())
	assert.NotEmpty(t, strings.TrimSpace(plain.Body.String()), r.name())
	return textOf(toast)
}

// users-admin case 15
func TestAccounts_AdminCreatesAUserWithANode(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			admin := withCookies(h.AdminCookie())

			rr := send(h, http.MethodPost, accountsPath, newUserForm("Bob", userPassword, userPassword, "lnd-2"), append(options, admin)...)

			assertAccepted(t, rr, "creation")
			bob := requireAccount(t, h, "bob")
			assert.Equal(t, accountdomain.RoleUser, bob.Role)
			assert.Equal(t, "lnd-2", bob.NodeID)
			assert.NoError(t, bcrypt.CompareHashAndPassword(bob.PasswordHash, []byte(userPassword)), "only a bcrypt hash is stored")

			cookie := loginCookie(t, h, "bob", userPassword)
			loginCookie(t, h, "Bob", userPassword) // usernames are not case sensitive
			assert.Equal(t, []string{"lnd-2"}, listedNodes(t, send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie))))
			assert.Equal(t, http.StatusForbidden,
				send(h, http.MethodGet, "/node/panel?id=lnd-0", nil, withCookies(cookie), asHTMX()).Code)
		})
	}
}

// users-admin case 15 (a user may have no node; the form cannot create a second admin)
func TestAccounts_CreatedAccountsAreAlwaysUsers(t *testing.T) {
	h := accountsHarness()
	form := newUserForm("carol", userPassword, userPassword, "")
	form.Set("role", "admin")

	rr := doHTMX(h, http.MethodPost, accountsPath, form)

	assertAccepted(t, rr, "creation without node")
	carol := requireAccount(t, h, "carol")
	assert.Equal(t, accountdomain.RoleUser, carol.Role)
	assert.Empty(t, carol.NodeID)
	loginCookie(t, h, "carol", userPassword)
}

// users-admin case 15: the list of accounts, JSON and HTML, never carries a password hash.
func TestAccounts_List(t *testing.T) {
	h := accountsHarness()
	alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	carol := h.CreateAccount("carol", userPassword, accountdomain.RoleUser, "")

	js := do(h, http.MethodGet, accountsPath, nil)
	htmx := doHTMX(h, http.MethodGet, accountsPath, nil)

	require.Equal(t, http.StatusOK, js.Code)
	assert.Contains(t, js.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, js.Header().Values("Vary"), "HX-Request")
	var list []map[string]any
	require.NoError(t, json.Unmarshal(js.Body.Bytes(), &list))
	byName := map[string]map[string]any{}
	for _, a := range list {
		name, _ := a["username"].(string)
		byName[name] = a
		for key := range a {
			assert.Contains(t, []string{"id", "username", "role", "nodeId", "email"}, key)
		}
	}
	require.Len(t, byName, 3)
	assert.Equal(t, "admin", byName[testsupport.AdminUsername]["role"])
	assert.Equal(t, "lnd-0", byName[testsupport.AdminUsername]["nodeId"])
	assert.Equal(t, alice.ID, byName["alice"]["id"])
	assert.Equal(t, "user", byName["alice"]["role"])
	assert.Equal(t, "lnd-1", byName["alice"]["nodeId"])
	assert.Equal(t, carol.ID, byName["carol"]["id"])
	assert.Contains(t, []any{nil, ""}, byName["carol"]["nodeId"])

	require.Equal(t, http.StatusOK, htmx.Code)
	assert.Contains(t, htmx.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, htmx.Header().Values("Vary"), "HX-Request")
	for _, value := range []string{testsupport.AdminUsername, "alice", "carol", "lnd-1"} {
		assert.Contains(t, htmx.Body.String(), value)
	}

	for _, a := range allAccounts(t, h) {
		for _, body := range []string{js.Body.String(), htmx.Body.String()} {
			assert.NotContains(t, body, string(a.PasswordHash))
			assert.NotContains(t, body, base64.StdEncoding.EncodeToString(a.PasswordHash))
		}
	}
}

// users-admin case 16
func TestAccounts_InvalidCreationIsRejectedWithAReadableError(t *testing.T) {
	long := strings.Repeat("p", 73)
	cases := []struct {
		name, cause string
		form        url.Values
	}{
		{"taken username", "taken", newUserForm("alice", userPassword, userPassword, "")},
		{"taken username, other case", "taken", newUserForm("ALICE", userPassword, userPassword, "")},
		{"admin username", "taken", newUserForm(testsupport.AdminUsername, userPassword, userPassword, "")},
		{"username too short", "username", newUserForm("ab", userPassword, userPassword, "")},
		{"username too long", "username", newUserForm(strings.Repeat("a", 33), userPassword, userPassword, "")},
		{"username with a space", "username", newUserForm("bad name", userPassword, userPassword, "")},
		{"missing username", "username", newUserForm("", userPassword, userPassword, "")},
		{"password of 7 bytes", "length", newUserForm("dave", "1234567", "1234567", "")},
		{"password of 73 bytes", "length", newUserForm("dave", long, long, "")},
		{"confirmation mismatch", "mismatch", newUserForm("dave", userPassword, userPassword+"x", "")},
	}
	messages := map[string]string{} // cause -> message
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := accountsHarness()
			h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
			before := allAccounts(t, h)

			message := assertRejected(t, h, appRoute{http.MethodPost, accountsPath, c.form}, h.AdminCookie())

			messages[c.cause] = message
			assert.ElementsMatch(t, before, allAccounts(t, h), "no account created or changed")
		})
	}
	// readable: the message tells the causes apart
	seen := map[string]string{}
	for cause, message := range messages {
		other, duplicate := seen[message]
		assert.False(t, duplicate, "%s and %s show the same message %q", cause, other, message)
		seen[message] = cause
	}
}

// users-admin case 17
func TestAccounts_ANodeHasAtMostOneAccount(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	bob := h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "")
	before := allAccounts(t, h)

	for name, r := range map[string]appRoute{
		"assign a taken node":           {http.MethodPut, assignPath, assignForm(bob.ID, "lnd-1")},
		"assign the admin's node":       {http.MethodPut, assignPath, assignForm(bob.ID, "lnd-0")},
		"create on a taken node":        {http.MethodPost, accountsPath, newUserForm("carol", userPassword, userPassword, "lnd-1")},
		"create on the admin's node":    {http.MethodPost, accountsPath, newUserForm("carol", userPassword, userPassword, "lnd-0")},
		"assign to an unknown account":  {http.MethodPut, assignPath, assignForm("no-such-account", "lnd-2")},
		"assign without account at all": {http.MethodPut, assignPath, assignForm("", "lnd-2")},
	} {
		t.Run(name, func(t *testing.T) {
			assertRejected(t, h, r, h.AdminCookie())
			assert.ElementsMatch(t, before, allAccounts(t, h))
		})
	}
}

// users-admin case 17: unassigning frees the node and takes effect on the open sessions.
func TestAccounts_UnassigningFreesTheNode(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := accountsHarness()
			alice := h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
			bob := h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "")
			aliceCookie := loginCookie(t, h, "alice", userPassword)
			bobCookie := loginCookie(t, h, "bob", userPassword)
			admin := append(options, withCookies(h.AdminCookie()))
			panel := func(c *http.Cookie) int {
				return send(h, http.MethodGet, "/node/panel?id=lnd-1", nil, withCookies(c), asHTMX()).Code
			}
			require.Equal(t, http.StatusOK, panel(aliceCookie))
			require.Equal(t, http.StatusForbidden, panel(bobCookie))

			assertAccepted(t, send(h, http.MethodPut, assignPath, assignForm(alice.ID, ""), admin...), "unassign")

			assert.Empty(t, requireAccount(t, h, "alice").NodeID)
			assert.Equal(t, http.StatusForbidden, panel(aliceCookie), "forbidden at once")
			assert.Empty(t, listedNodes(t, send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(aliceCookie))))

			assertAccepted(t, send(h, http.MethodPut, assignPath, assignForm(bob.ID, "lnd-1"), admin...), "reassign")

			assert.Equal(t, "lnd-1", requireAccount(t, h, "bob").NodeID)
			assert.Equal(t, http.StatusOK, panel(bobCookie), "allowed at once")
		})
	}
}

// users-admin case 18
func TestAccounts_UnknownOrInvalidNodeIsRejected(t *testing.T) {
	for _, nodeID := range []string{"lnd-9", "bad id", "../lnd-1"} {
		t.Run(nodeID, func(t *testing.T) {
			h := accountsHarness()
			bob := h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "")
			before := allAccounts(t, h)

			assertRejected(t, h, appRoute{http.MethodPost, accountsPath, newUserForm("carol", userPassword, userPassword, nodeID)}, h.AdminCookie())
			assertRejected(t, h, appRoute{http.MethodPut, assignPath, assignForm(bob.ID, nodeID)}, h.AdminCookie())

			assert.ElementsMatch(t, before, allAccounts(t, h))
		})
	}
}

// users-admin case 19
func TestAccounts_RegularUsersAreForbidden(t *testing.T) {
	for _, ownNode := range []string{"lnd-1", ""} {
		for kind, options := range clientKinds {
			t.Run(kind+" node="+ownNode, func(t *testing.T) {
				h := accountsHarness()
				mallory := h.CreateAccount("mallory", userPassword, accountdomain.RoleUser, ownNode)
				cookie := loginCookie(t, h, "mallory", userPassword)
				before := allAccounts(t, h)

				for _, r := range []appRoute{
					{http.MethodGet, accountsPath, nil},
					{http.MethodPost, accountsPath, newUserForm("eve", userPassword, userPassword, "")},
					{http.MethodPut, assignPath, assignForm(mallory.ID, "lnd-2")},
					{http.MethodGet, adminUsersPath, nil},
					{http.MethodGet, nodePoolPath, nil},
					{http.MethodPost, nodePoolPath, url.Values{}},
					{http.MethodGet, setupNodePath, nil},
					{http.MethodPost, setupWalletPath, url.Values{"password": {userPassword}, "confirm": {userPassword}}},
				} {
					rr := send(h, r.method, r.path, r.form, append(options, withCookies(cookie))...)

					assert.Equal(t, http.StatusForbidden, rr.Code, r.name())
				}
				assert.ElementsMatch(t, before, allAccounts(t, h))
				assert.Empty(t, h.GrpcFactory.Connections, "no node is reached")
			})
		}
	}
}

// users-admin follow-up F1: the node of the admin never changes, so it never becomes free.
func TestAccounts_TheAdminsNodeCannotBeChanged(t *testing.T) {
	for name, nodeID := range map[string]string{
		"unassign":             "",
		"move to a free node":  "lnd-2",
		"assign its own again": "lnd-0",
	} {
		t.Run(name, func(t *testing.T) {
			h := accountsHarness()
			admin := requireAccount(t, h, testsupport.AdminUsername)
			before := allAccounts(t, h)

			assertRejected(t, h, appRoute{http.MethodPut, assignPath, assignForm(admin.ID, nodeID)}, h.AdminCookie())

			assert.ElementsMatch(t, before, allAccounts(t, h))
		})
	}
}

// users-admin follow-up F4: the HTML contract of the page changing the password.
func TestAccountPage_PasswordForm(t *testing.T) {
	h := accountsHarness()
	for name, cookie := range map[string]*http.Cookie{
		"admin":               h.AdminCookie(),
		"user without a node": h.LoginAs(accountdomain.RoleUser, ""),
	} {
		t.Run(name, func(t *testing.T) {
			full := send(h, http.MethodGet, accountPath, nil, withCookies(cookie))
			fragment := send(h, http.MethodGet, accountPath, nil, withCookies(cookie), asHTMX())

			require.Equal(t, http.StatusOK, full.Code)
			assert.True(t, activeMenuLink(full.Body.String(), accountPath))
			assertFragmentOnly(t, fragment, accountPath)
			for _, doc := range []*html.Node{parseDocument(t, full.Body.String()), parseHTML(t, fragment.Body.String())} {
				form := one(t, doc, withValue("hx-post", passwordPath), "password form")
				assert.Equal(t, "form", form.Data)
				fields := []string{"currentPassword", "password", "confirm"}
				assertFields(t, form, fields, fields...)
			}
		})
	}
}

// menuOf returns the menu of a full page or of an htmx page fragment.
func menuOf(t *testing.T, body string) *html.Node {
	t.Helper()
	return one(t, parseDocument(t, body), withID("menu"), "#menu")
}

// users-admin case 19
func TestMenu_UsersEntryIsForTheAdminOnly(t *testing.T) {
	h := accountsHarness()
	user := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	for kind, options := range clientKinds {
		userMenu := menuOf(t, send(h, http.MethodGet, "/node", nil, append(options, withCookies(user))...).Body.String())
		assert.Empty(t, elementsWhere(userMenu, withValue("hx-get", adminUsersPath)), "user, %s", kind)

		adminMenu := menuOf(t, send(h, http.MethodGet, "/node", nil, append(options, withCookies(h.AdminCookie()))...).Body.String())
		assert.Len(t, elementsWhere(adminMenu, withValue("hx-get", adminUsersPath)), 1, "admin, %s", kind)
	}
}

// users-admin cases 15 and 19: the HTML contract of the admin user page.
func TestAdminUsersPage(t *testing.T) {
	h := accountsHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")

	full := doPlain(h, http.MethodGet, adminUsersPath, nil)
	fragment := doHTMX(h, http.MethodGet, adminUsersPath, nil)
	list := doHTMX(h, http.MethodGet, accountsPath, nil)

	require.Equal(t, http.StatusOK, full.Code)
	assert.True(t, strings.HasPrefix(full.Body.String(), "<!DOCTYPE html>"))
	assert.True(t, activeMenuLink(full.Body.String(), adminUsersPath))
	assertFragmentOnly(t, fragment, adminUsersPath)
	page := full.Body.String()
	assert.True(t, strings.Contains(page, `hx-get="`+accountsPath+`"`) || strings.Contains(page, "alice"),
		"the page shows the accounts, directly or by loading the list")

	both := page + list.Body.String()
	create := formBody(both, "post", accountsPath)
	require.NotEmpty(t, create, "a form creating a user")
	assertFields(t, parseHTML(t, create), []string{"username", "password", "confirm", "nodeId"}, "password", "confirm")
	assign := formBody(both, "put", assignPath)
	require.NotEmpty(t, assign, "a form assigning a node")
	assertFields(t, parseHTML(t, assign), []string{"accountId", "nodeId"})

	// every link resolves
	for _, m := range hxLinkRe.FindAllStringSubmatch(both, -1) {
		method, path := strings.ToUpper(m[1]), m[2]
		if path == logoutPath {
			continue // see TestMenu_ShowsTheUserAndResolves
		}
		var form url.Values
		if method != http.MethodGet {
			form = url.Values{}
		}
		rr := doHTMX(h, method, path, form)
		assert.NotContains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rr.Code, "%s %s", method, path)
	}

	// the setup flow lands on /setup/node
	assert.Less(t, doPlain(h, http.MethodGet, setupNodePath, nil).Code, http.StatusBadRequest)
}

// users-admin case 24
func TestMenu_ShowsTheUserAndResolves(t *testing.T) {
	for _, username := range []string{testsupport.AdminUsername, "carol"} {
		t.Run(username, func(t *testing.T) {
			h := accountsHarness()
			var cookie *http.Cookie
			if username == testsupport.AdminUsername {
				cookie = h.AdminCookie()
			} else {
				h.CreateAccount(username, userPassword, accountdomain.RoleUser, "lnd-1")
				cookie = loginCookie(t, h, username, userPassword)
			}

			links := map[string]string{} // path -> method
			for kind, options := range clientKinds {
				menu := menuOf(t, send(h, http.MethodGet, "/node", nil, append(options, withCookies(cookie))...).Body.String())

				assert.Contains(t, textOf(menu), username, kind)
				one(t, menu, withValue("hx-post", logoutPath), "logout control, "+kind)
				for _, method := range []string{"get", "post", "put", "delete"} {
					for _, n := range elementsWhere(menu, withAttribute("hx-"+method)) {
						links[valueOf(n, "hx-"+method)] = strings.ToUpper(method)
					}
				}
			}

			for path, method := range links {
				if method != http.MethodGet {
					continue
				}
				rr := send(h, method, path, nil, withCookies(cookie), asHTMX())
				assert.Equal(t, http.StatusOK, rr.Code, "menu link %s", path)
			}
			// last, since it ends the session
			assert.Equal(t, http.MethodPost, links[logoutPath])
			out := send(h, http.MethodPost, logoutPath, url.Values{}, withCookies(cookie), asHTMX())
			assert.Less(t, out.Code, http.StatusBadRequest)
			assertSignedOut(t, h, cookie, "after the menu logout")
		})
	}
}

func passwordForm(current, password, confirm string) url.Values {
	return url.Values{"currentPassword": {current}, "password": {password}, "confirm": {confirm}}
}

const newPassword = "N3w-Passw0rd-of-alice"

// users-admin case 20
func TestPassword_RejectedChanges(t *testing.T) {
	long := strings.Repeat("p", 73)
	for name, form := range map[string]url.Values{
		"wrong current password":   passwordForm("not-the-password", newPassword, newPassword),
		"missing current password": passwordForm("", newPassword, newPassword),
		"new password of 7 bytes":  passwordForm(userPassword, "1234567", "1234567"),
		"new password of 73 bytes": passwordForm(userPassword, long, long),
		"confirmation mismatch":    passwordForm(userPassword, newPassword, newPassword+"x"),
	} {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
			cookie := loginCookie(t, h, "alice", userPassword)
			before := requireAccount(t, h, "alice")

			assertRejected(t, h, appRoute{http.MethodPost, passwordPath, form}, cookie)

			assert.Equal(t, before.PasswordHash, requireAccount(t, h, "alice").PasswordHash)
			assertSignedIn(t, h, cookie, "a rejected change keeps the session")
		})
	}
}

// users-admin case 20: the passwords are read from the POST body only.
func TestPassword_QueryStringIsIgnored(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
	cookie := loginCookie(t, h, "alice", userPassword)
	before := requireAccount(t, h, "alice")

	rr := send(h, http.MethodPost, passwordPath+"?"+passwordForm(userPassword, newPassword, newPassword).Encode(), url.Values{}, withCookies(cookie))

	assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
	assert.Equal(t, before.PasswordHash, requireAccount(t, h, "alice").PasswordHash)
}

// users-admin case 20: a change replaces the password and signs out every other session.
func TestPassword_Change(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "")
			current := loginCookie(t, h, "alice", userPassword)
			elsewhere := loginCookie(t, h, "alice", userPassword)
			admin := h.AdminCookie()
			adminHash := requireAccount(t, h, testsupport.AdminUsername).PasswordHash
			form := passwordForm(userPassword, newPassword, newPassword)
			form.Set("username", testsupport.AdminUsername) // only the own account can change

			rr := send(h, http.MethodPost, passwordPath, form, append(options, withCookies(current))...)

			assertAccepted(t, rr, "password change")
			fresh := cookieNamed(rr, authCookie)
			require.NotNil(t, fresh, "a new token is returned")
			assert.NotEqual(t, current.Value, fresh.Value)
			assert.True(t, fresh.HttpOnly)
			assert.Equal(t, http.SameSiteLaxMode, fresh.SameSite)
			assertSignedIn(t, h, fresh, "new token")
			assertSignedOut(t, h, current, "previous token")
			assertSignedOut(t, h, elsewhere, "other session of the account")
			assertSignedIn(t, h, admin, "session of another account")
			assert.Equal(t, adminHash, requireAccount(t, h, testsupport.AdminUsername).PasswordHash)

			assert.Equal(t, http.StatusUnauthorized, login(h, "alice", userPassword).Code, "old password")
			loginCookie(t, h, "alice", newPassword)
		})
	}
}

// users-admin case 21: no password and no setup code is ever echoed or logged.
func TestSecrets_NeverEchoedNorLogged(t *testing.T) {
	const (
		adminPw    = "Adm1n-S3cret-Value"
		mismatchPw = "M1smatch-S3cret-Value"
		wrongPw    = "Wr0ng-S3cret-Value"
		alicePw    = "Al1ce-S3cret-Value"
		nextPw     = "N3xt-S3cret-Value"
		wrongCode  = "WRONGCODEWRONGCODEWRONGCODE"
	)
	h := testsupport.NewTestHarnessFresh()
	knownNodes(h, "lnd-0", "lnd-1")
	h.GrpcFactory.Err = assert.AnError

	var responses []*httptest.ResponseRecorder
	var code string
	output := captureOutput(t, func() {
		code = h.IssueSetupCode()
		call := func(method, path string, form url.Values, options ...requestOption) *httptest.ResponseRecorder {
			rr := send(h, method, path, form, options...)
			responses = append(responses, rr)
			return rr
		}
		call(http.MethodGet, setupPath, nil)
		call(http.MethodPost, setupPath, setupForm(wrongCode, "root", adminPw, adminPw))
		call(http.MethodPost, setupPath, setupForm(code, "root", adminPw, mismatchPw))
		call(http.MethodPost, setupPath, setupForm(code, "no good", adminPw, adminPw))
		done := call(http.MethodPost, setupPath, setupForm(code, "root", adminPw, adminPw))
		assert.Equal(t, http.StatusSeeOther, done.Code)
		call(http.MethodPost, setupPath, setupForm(code, "root", adminPw, adminPw))

		call(http.MethodPost, loginPath, loginForm("root", wrongPw))
		call(http.MethodPost, loginPath, loginForm("nobody", wrongPw))
		admin := withCookies(cookieNamed(call(http.MethodPost, loginPath, loginForm("root", adminPw)), authCookie))

		for _, options := range clientKinds {
			options = append(options, admin)
			call(http.MethodPost, accountsPath, newUserForm("alice", alicePw, alicePw, "lnd-1"), options...)
			call(http.MethodPost, accountsPath, newUserForm("bob", alicePw, mismatchPw, ""), options...)
			call(http.MethodGet, accountsPath, nil, options...)
			call(http.MethodGet, adminUsersPath, nil, options...)
		}

		alice := withCookies(cookieNamed(call(http.MethodPost, loginPath, loginForm("alice", alicePw)), authCookie))
		for _, options := range clientKinds {
			call(http.MethodPost, passwordPath, passwordForm(wrongPw, nextPw, nextPw), append(options, alice)...)
			call(http.MethodPost, passwordPath, passwordForm(alicePw, nextPw, mismatchPw), append(options, alice)...)
		}
		changed := call(http.MethodPost, passwordPath, passwordForm(alicePw, nextPw, nextPw), alice, asHTMX())
		assertAccepted(t, changed, "password change")
	})

	require.NotEmpty(t, code)
	secrets := []string{adminPw, mismatchPw, wrongPw, alicePw, nextPw, wrongCode, code, strings.ReplaceAll(code, "-", "")}
	for _, secret := range secrets {
		assert.NotContains(t, output, secret, "logged")
		for i, rr := range responses {
			assert.NotContains(t, rr.Body.String(), secret, "body of response %d", i)
			for name, values := range rr.Header() {
				assert.NotContains(t, strings.Join(values, " "), secret, "header %s of response %d", name, i)
			}
		}
	}
}
