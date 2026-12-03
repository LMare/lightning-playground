package web

import (
	"bytes"
	"log"
	"net/http"
)

// The login and setup pages are shown without a session: they have their own shell, which loads
// nothing needing one (no htmx request, no event stream).

// RenderLogin renders the login page, with the reason of a refusal when message is not empty.
func (h *Handler) RenderLogin(w http.ResponseWriter, status int, message string) {
	renderPublicPage(w, status, "loginPage.gohtml", message)
}

// RenderSetup renders the first-run setup page, with the reason of a refusal when message is not
// empty.
func (h *Handler) RenderSetup(w http.ResponseWriter, status int, message string) {
	renderPublicPage(w, status, "setupPage.gohtml", message)
}

// RenderSetPassword renders the page of a one-time link: the form when a token is given, else only
// the reason of the refusal. The link is a secret: the page is not cached and sends no referrer.
func (h *Handler) RenderSetPassword(w http.ResponseWriter, status int, token, message string) {
	renderPublicPageWith(w, status, "setPasswordPage.gohtml", map[string]any{"Error": message, "Token": token})
}

// RenderForgot renders the page asking for a reset link. Once a request is made (sent), it adds a
// notice that is the same whatever the address, and the address is never shown again.
func (h *Handler) RenderForgot(w http.ResponseWriter, sent bool) {
	renderPublicPageWith(w, http.StatusOK, "forgotPage.gohtml", map[string]any{"Sent": sent})
}

func renderPublicPage(w http.ResponseWriter, status int, name, message string) {
	renderPublicPageWith(w, status, name, map[string]any{"Error": message})
}

func renderPublicPageWith(w http.ResponseWriter, status int, name string, data map[string]any) {
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, name, data); err != nil {
		log.Printf("[ERROR] rendering page %s: %v", name, err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	w.Write(out.Bytes())
}
