package authhttp

import (
	"errors"
	"net/http"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
)

// The pages of a one-time link (invitation) are public. The token comes from the address of the
// GET and from the body of the POST only; it is never logged, and only shown again on the form
// that still needs it.

const invalidLinkMessage = "This link is invalid or has expired."

// HandleSetPasswordPage shows the form to choose a password, when the link is valid.
func (h *Handler) HandleSetPasswordPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	err := h.resets.CheckToken(r.Context(), token)
	switch {
	case err == nil:
		h.pages.RenderSetPassword(w, http.StatusOK, token, "")
	case errors.Is(err, domain.ErrInvalidToken):
		h.pages.RenderSetPassword(w, http.StatusBadRequest, "", invalidLinkMessage)
	default:
		common.LogException(err)
		h.pages.RenderSetPassword(w, http.StatusInternalServerError, "", "Unable to check the link, try again.")
	}
}

// HandleSetPassword sets the password the link allows, then sends the user to the login page. The
// token and the passwords are only read from the POST body.
func (h *Handler) HandleSetPassword(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("token")
	err := h.resets.SetPassword(r.Context(), token, r.PostFormValue("password"), r.PostFormValue("confirm"))
	if err == nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, loginPath, http.StatusSeeOther)
		return
	}
	message, known := userMessage(err)
	switch {
	case errors.Is(err, domain.ErrInvalidToken):
		h.pages.RenderSetPassword(w, http.StatusBadRequest, "", invalidLinkMessage)
	case known:
		// a typo: the form is shown again, with the same link
		h.pages.RenderSetPassword(w, http.StatusBadRequest, token, message)
	default:
		common.LogException(err)
		h.pages.RenderSetPassword(w, http.StatusInternalServerError, token, "Unable to set the password, try again.")
	}
}
