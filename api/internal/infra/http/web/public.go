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

func renderPublicPage(w http.ResponseWriter, status int, name, message string) {
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, name, map[string]any{"Error": message}); err != nil {
		log.Printf("[ERROR] rendering page %s: %v", name, err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(out.Bytes())
}
