// Package authhttp holds the authentication of the application router (session cookie, CSRF
// check), and the handlers of setup, login, logout, password and accounts.
package authhttp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

// Pages renders the pages shown without a session. A non-empty message is the reason of a refusal.
type Pages interface {
	RenderLogin(w http.ResponseWriter, status int, message string)
	RenderSetup(w http.ResponseWriter, status int, message string)
	// RenderSetPassword shows the form of a one-time link; without a token it only shows the reason
	// of a refusal.
	RenderSetPassword(w http.ResponseWriter, status int, token, message string)
	// RenderForgot shows the form asking for a reset link; sent adds the notice that follows a
	// request, the same whatever the address.
	RenderForgot(w http.ResponseWriter, sent bool)
}

// NodeAccess withdraws the access an account was given to its node. It belongs to the lightning
// context: these handlers compose it with the account use cases.
type NodeAccess interface {
	Revoke(ctx context.Context, ownerID string) error
}

// Config is what the handlers take from the application configuration.
type Config struct {
	CookieSecure  string // "auto", "true" or "false"
	BootstrapNode string // node given to the admin by the setup
	// SessionCheckInterval is how often the session of an open stream is checked again; zero or
	// negative: the default.
	SessionCheckInterval time.Duration
}

// Handler serves the account routes and protects the other ones (RequireAuth).
type Handler struct {
	auth     *application.AuthService
	setup    *application.SetupService
	accounts *application.AccountService
	resets   *application.PasswordResetService
	access   NodeAccess
	states   NodeStates
	pages    Pages
	cookies  cookiePolicy
	// bootstrapNode is the node given to the admin by the setup.
	bootstrapNode        string
	sessionCheckInterval time.Duration
}

// NewHandler builds the authentication handlers.
func NewHandler(auth *application.AuthService, setup *application.SetupService, accounts *application.AccountService, resets *application.PasswordResetService, access NodeAccess, states NodeStates, pages Pages, conf Config) *Handler {
	if conf.SessionCheckInterval <= 0 {
		conf.SessionCheckInterval = defaultSessionCheckInterval
	}
	return &Handler{
		auth:                 auth,
		setup:                setup,
		accounts:             accounts,
		resets:               resets,
		access:               access,
		states:               states,
		pages:                pages,
		cookies:              cookiePolicy{secureMode: conf.CookieSecure},
		bootstrapNode:        conf.BootstrapNode,
		sessionCheckInterval: conf.SessionCheckInterval,
	}
}

// errorMessages are the readable messages of the account business errors.
var errorMessages = []struct {
	sentinel error
	message  string
}{
	{domain.ErrInvalidCredentials, "Wrong current password."},
	{domain.ErrInvalidSetupCode, "Invalid or expired setup code."},
	{domain.ErrSetupDone, "Setup is already done, log in."},
	{domain.ErrInvalidUsername, "Invalid username: 3 to 32 characters among letters, digits, '_' and '-'."},
	{domain.ErrUsernameTaken, "This username is already taken."},
	{domain.ErrPasswordTooShort, "The password is too short: at least 8 bytes."},
	{domain.ErrPasswordTooLong, "The password is too long: at most 72 bytes."},
	{domain.ErrPasswordMismatch, "The confirmation does not match the password."},
	{domain.ErrNodeAlreadyAssigned, "This node is already assigned to another account."},
	{domain.ErrUnknownNode, "Unknown node."},
	{domain.ErrAdminNodeFixed, "The node of the admin cannot be changed."},
	{domain.ErrAccountNotFound, "Unknown account."},
	{domain.ErrInvalidEmail, "Invalid email address."},
	{domain.ErrEmailTaken, "This email is already used by another account."},
	{domain.ErrNoEmail, "This account has no email."},
	{domain.ErrMailDisabled, "Sending mail is not configured."},
	{domain.ErrInvalidToken, "This link is invalid or has expired."},
}

// userMessage looks up the readable message of a business error.
func userMessage(err error) (string, bool) {
	for _, rule := range errorMessages {
		if errors.Is(err, rule.sentinel) {
			return rule.message, true
		}
	}
	return "", false
}

// failAction answers a refused account action: the reason of a business error, else fallback.
func failAction(w http.ResponseWriter, r *http.Request, fallback string, err error) {
	if errors.Is(err, domain.ErrForbidden) {
		common.Forbidden(w, "Reserved to the admin.")
		return
	}
	if message, ok := userMessage(err); ok {
		common.FailCheck(w, r, message, err)
		return
	}
	common.Fail(w, r, fallback, err)
}

// clientOf identifies the client of a request in the logs.
func clientOf(r *http.Request) string {
	return fmt.Sprintf("remote=%q forwarded=%q", r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
}

// signIn gives the browser the session just opened, and a new notification audience.
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request, token, target string) {
	h.cookies.set(w, r, token)
	common.RotateSession(w)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// HandleLoginPage shows the login form.
func (h *Handler) HandleLoginPage(w http.ResponseWriter, r *http.Request) {
	h.pages.RenderLogin(w, http.StatusOK, "")
}

// HandleLogin signs in. The credentials are only read from the POST body, and the password is
// never logged.
func (h *Handler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	username := r.PostFormValue("username")
	token, _, err := h.auth.Login(r.Context(), username, r.PostFormValue("password"))
	if errors.Is(err, domain.ErrInvalidCredentials) {
		// only a well formed username is logged: anything else could be a password typed there
		name, parseErr := domain.ParseUsername(username)
		if parseErr != nil {
			name = "(invalid)"
		}
		log.Printf("[WARN] failed login: username=%q %s", name, clientOf(r))
		h.pages.RenderLogin(w, http.StatusUnauthorized, "Invalid username or password.")
		return
	}
	if err != nil {
		common.LogException(err)
		h.pages.RenderLogin(w, http.StatusInternalServerError, "Unable to log in, try again.")
		return
	}
	h.signIn(w, r, token, "/")
}

// setupOpen answers 404 once the setup is done.
func (h *Handler) setupOpen(w http.ResponseWriter, r *http.Request) bool {
	done, err := h.setup.IsDone(r.Context())
	if err != nil {
		common.Fail(w, r, "Unable to check the setup.", err)
		return false
	}
	if done {
		http.NotFound(w, r)
		return false
	}
	return true
}

// HandleSetupPage shows the first-run setup form.
func (h *Handler) HandleSetupPage(w http.ResponseWriter, r *http.Request) {
	if h.setupOpen(w, r) {
		h.pages.RenderSetup(w, http.StatusOK, "")
	}
}

// HandleSetup creates the admin. The code and the password are only read from the POST body and
// never logged or sent back.
func (h *Handler) HandleSetup(w http.ResponseWriter, r *http.Request) {
	if !h.setupOpen(w, r) {
		return
	}
	token, _, err := h.setup.Complete(r.Context(), r.PostFormValue("code"), r.PostFormValue("username"),
		r.PostFormValue("password"), r.PostFormValue("confirm"), h.bootstrapNode)
	if err == nil {
		h.signIn(w, r, token, setupNodePath)
		return
	}
	message, ok := userMessage(err)
	switch {
	case errors.Is(err, domain.ErrSetupDone):
		h.pages.RenderSetup(w, http.StatusConflict, message)
	case ok:
		log.Printf("[WARN] failed setup: %v %s", err, clientOf(r))
		h.pages.RenderSetup(w, http.StatusBadRequest, message)
	default:
		common.LogException(err)
		h.pages.RenderSetup(w, http.StatusInternalServerError, "Unable to complete the setup, try again.")
	}
}

// HandleLogout ends the session and sends the browser to the login page.
func (h *Handler) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.Logout(r.Context(), tokenOf(r)); err != nil {
		common.Fail(w, r, "Unable to log out.", err)
		return
	}
	h.cookies.clear(w, r)
	common.RotateSession(w)
	if common.IsHTMX(r) {
		w.Header().Set("HX-Redirect", loginPath)
		common.OkNoContent(w)
		return
	}
	http.Redirect(w, r, loginPath, http.StatusSeeOther)
}

// HandleChangePassword changes the password of the signed-in account, which signs out its other
// sessions. The passwords are only read from the POST body and never logged.
func (h *Handler) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	token, err := h.auth.ChangePassword(r.Context(), principal.AccountID,
		r.PostFormValue("currentPassword"), r.PostFormValue("password"), r.PostFormValue("confirm"))
	if err != nil {
		failAction(w, r, "Unable to change the password.", err)
		return
	}
	h.cookies.set(w, r, token)
	if common.IsHTMX(r) {
		common.HTMXMessageOk(w, "Password changed.")
		return
	}
	common.OkNoContent(w)
}

// HandleChangeEmail sets, replaces or clears the email of the signed-in account, which needs the
// current password. Only the principal is changed; the fields are only read from the POST body and
// neither the password nor the address is logged.
func (h *Handler) HandleChangeEmail(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	err := h.auth.ChangeEmail(r.Context(), principal.AccountID, r.PostFormValue("currentPassword"), r.PostFormValue("email"))
	if err != nil {
		if errors.Is(err, domain.ErrEmailTaken) && !common.IsHTMX(r) {
			common.LogException(err)
			w.Header().Add("Vary", "HX-Request")
			http.Error(w, "This email is already used by another account.", http.StatusConflict)
			return
		}
		failAction(w, r, "Unable to change the email.", err)
		return
	}
	if common.IsHTMX(r) {
		common.HTMXMessageOk(w, "Email saved.")
		return
	}
	common.OkNoContent(w)
}

// HandleForgotPage shows the form asking for a reset link.
func (h *Handler) HandleForgotPage(w http.ResponseWriter, r *http.Request) {
	h.pages.RenderForgot(w, false)
}

// HandleForgot asks for a reset link. The answer is the same whatever happens (known address or
// not, mail sent or not), so that it cannot be used to find out which addresses have an account.
func (h *Handler) HandleForgot(w http.ResponseWriter, r *http.Request) {
	if err := h.resets.RequestReset(r.Context(), r.PostFormValue("email")); err != nil {
		common.LogException(err)
	}
	h.pages.RenderForgot(w, true)
}

// HandleListAccounts shows the accounts, with the forms to create one and to assign the nodes.
func (h *Handler) HandleListAccounts(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	accounts, err := h.accounts.ListAccounts(r.Context(), principal)
	if err != nil {
		failAction(w, r, "Unable to list the accounts.", err)
		return
	}
	dtos := toAccountDTOs(accounts)
	if !common.IsHTMX(r) {
		common.JSONResponse(w, dtos)
		return
	}
	// without the node list the accounts are still shown, only no node can be picked
	pool, err := h.accounts.NodePool(r.Context(), principal)
	if err != nil {
		common.LogException(err)
	}
	fresh, used := h.splitFreeNodes(r.Context(), pool.Free)
	common.HTMXResponse(w, templates, "accounts.gohtml", accountsView{
		Accounts: dtos, FreshNodes: fresh, UsedNodes: used, Pool: toPoolView(pool),
	})
}

// HandleCreateAccount creates a user.
func (h *Handler) HandleCreateAccount(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	_, err := h.accounts.CreateUserWithEmail(r.Context(), principal, r.PostFormValue("username"), r.PostFormValue("email"),
		r.PostFormValue("password"), r.PostFormValue("confirm"), r.PostFormValue("nodeId"))
	if err != nil {
		failInvitation(w, r, "Unable to create the user.", err)
		return
	}
	accountsChanged(w, r, "User created.")
}

// HandleResendInvitation mails a new link to the email of an account.
func (h *Handler) HandleResendInvitation(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	if err := h.accounts.ResendInvite(r.Context(), principal, r.PostFormValue("accountId")); err != nil {
		failInvitation(w, r, "Unable to send the invitation.", err)
		return
	}
	accountsChanged(w, r, "Invitation sent.")
}

// invitationRefusals are the plain statuses of the refusals of an invitation; the other business
// errors are bad requests.
var invitationRefusals = []struct {
	sentinel error
	status   int
}{
	{domain.ErrEmailTaken, http.StatusConflict},
	{domain.ErrNoEmail, http.StatusConflict},
	{domain.ErrAccountNotFound, http.StatusNotFound},
	{domain.ErrMailDisabled, http.StatusNotImplemented},
}

// failInvitation answers a refused creation or invitation: the reason of a business error with its
// status, else a generic failure that does not tell the cause (the mail server error stays in the
// logs).
func failInvitation(w http.ResponseWriter, r *http.Request, fallback string, err error) {
	message, known := userMessage(err)
	if known && !common.IsHTMX(r) {
		for _, refusal := range invitationRefusals {
			if errors.Is(err, refusal.sentinel) {
				common.LogException(err)
				w.Header().Add("Vary", "HX-Request")
				http.Error(w, message, refusal.status)
				return
			}
		}
	}
	failAction(w, r, fallback, err)
}

// HandleAssignNode gives a node to an account, or takes it away with an empty node id, then revokes
// what the account was using on its former node.
func (h *Handler) HandleAssignNode(w http.ResponseWriter, r *http.Request) {
	principal, _ := common.PrincipalFrom(r.Context())
	accountID := r.PostFormValue("accountId")
	err := h.accounts.AssignNode(r.Context(), principal, accountID, r.PostFormValue("nodeId"))
	if err != nil {
		failAction(w, r, "Unable to assign the node.", err)
		return
	}
	// the assignment is saved, and the account is refused its former node from now on: a failed
	// revocation is logged, and does not turn the answer into a failure
	if err := h.access.Revoke(r.Context(), accountID); err != nil {
		log.Printf("[ERROR] node of account %q changed, but its former access is not revoked", accountID)
		common.LogException(err)
	}
	accountsChanged(w, r, "Node assignment saved.")
}

// accountsChanged answers a successful change of the accounts: the page reloads the list.
func accountsChanged(w http.ResponseWriter, r *http.Request, message string) {
	if common.IsHTMX(r) {
		w.Header().Set("HX-Trigger", "accounts-changed")
		common.HTMXMessageOk(w, message)
		return
	}
	common.OkNoContent(w)
}
