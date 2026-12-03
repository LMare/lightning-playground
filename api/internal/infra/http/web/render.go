// Package web holds every navigable page (home, node, account, users, setup, login), the HTML
// shells (layout and menu, public pages) and the static assets. Its pages only compose the UI;
// the node panel and the page of the bootstrap node alone read the state of their node.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"log"
	"net/http"

	"github.com/Lmare/lightning-playground/api/internal/infra/http/common"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
)

//go:embed templates/*.gohtml
var templatesFS embed.FS

var templates = template.Must(template.New("").
	Funcs(template.FuncMap{"satAttr": common.SatAttr}).
	ParseFS(templatesFS, "templates/*.gohtml"))

// ActivePage identifies the menu entry to highlight; menu.gohtml compares on these values.
type ActivePage string

const (
	PageHello   ActivePage = "hello"
	PageNode    ActivePage = "node"
	PageGraph   ActivePage = "graph"
	PageAccount ActivePage = "account"
	PageUsers   ActivePage = "users"
)

// menuUser is the signed-in account shown by the menu.
type menuUser struct {
	Username string
	IsAdmin  bool
}

// menuUserOf is nil when the request has no principal: the menu then shows no account entry.
func menuUserOf(r *http.Request) *menuUser {
	principal, ok := common.PrincipalFrom(r.Context())
	if !ok {
		return nil
	}
	return &menuUser{Username: string(principal.Username), IsAdmin: principal.IsAdmin()}
}

// Page describes the shell around a page body.
type Page struct {
	Title      string // rendered as "Lightning Playground - <Title>"
	ActivePage ActivePage
}

// RenderPage executes the template `name` of tmpl with data. HTMX navigation (not a history
// restore) gets the body only; otherwise the body is wrapped in layout.gohtml, with a new tab id.
func RenderPage(w http.ResponseWriter, r *http.Request, page Page, tmpl *template.Template, name string, data any) {
	var body bytes.Buffer
	if err := tmpl.ExecuteTemplate(&body, name, data); err != nil {
		log.Printf("[ERROR] rendering page %s: %v", name, err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	partial := common.IsHTMX(r) && r.Header.Get("HX-History-Restore-Request") != "true"
	var out bytes.Buffer
	if partial {
		out = body
		// the menu follows the page: sent out-of-band so the server owns the active state
		if err := templates.ExecuteTemplate(&out, "menu", map[string]any{"ActivePage": page.ActivePage, "User": menuUserOf(r), "OOB": true}); err != nil {
			log.Printf("[ERROR] rendering menu for %s: %v", name, err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	} else {
		notificationInfo, err := common.NotificationTemplate(sse.LevelInfo)
		if err != nil {
			log.Printf("[ERROR] rendering notification templates for %s: %v", name, err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		notificationError, err := common.NotificationTemplate(sse.LevelError)
		if err != nil {
			log.Printf("[ERROR] rendering notification templates for %s: %v", name, err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if err := templates.ExecuteTemplate(&out, "layout.gohtml", map[string]any{
			"Title":             page.Title,
			"ActivePage":        page.ActivePage,
			"User":              menuUserOf(r),
			"Content":           template.HTML(body.String()),
			"TabID":             common.NewAudienceID(),
			"NotificationInfo":  notificationInfo,
			"NotificationError": notificationError,
		}); err != nil {
			log.Printf("[ERROR] rendering layout for %s: %v", name, err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Add("Vary", "HX-Request")
	w.Write(out.Bytes())
}
