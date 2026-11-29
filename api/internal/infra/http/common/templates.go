package common

import (
	"embed"
	"html/template"
	"strings"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

//go:embed templates/*.gohtml
var messageFS embed.FS

// messageTemplates holds the notification and its out-of-band wrappers, shared by every handler.
var messageTemplates = template.Must(template.ParseFS(messageFS, "templates/*.gohtml"))

// notificationView is the data of the "notification" template.
type notificationView struct {
	Level   string
	Code    string
	Message string
}

// newNotificationView falls back to info on an empty or unknown level.
func newNotificationView(level sse.Level, code sse.Code, message string) notificationView {
	switch level {
	case sse.LevelSuccess, sse.LevelError:
	default:
		level = sse.LevelInfo
	}
	return notificationView{Level: string(level), Code: string(code), Message: message}
}

// RenderNotification renders the message, escaped, as a notification of the level, carrying the
// code (possibly empty) a client can react to.
func RenderNotification(level sse.Level, code sse.Code, message string) (string, error) {
	var out strings.Builder
	if err := messageTemplates.ExecuteTemplate(&out, "notification", newNotificationView(level, code, message)); err != nil {
		return "", exception.NewError("Failed to render a notification", err)
	}
	return out.String(), nil
}

// NotificationTemplate renders an empty notification of the level, for the client-side <template>
// the layout embeds: generic.js clones it and fills in the message when showing a toast that was
// never produced server-side (e.g. after a successful clipboard copy).
func NotificationTemplate(level sse.Level) (template.HTML, error) {
	rendered, err := RenderNotification(level, "", "")
	if err != nil {
		return "", err
	}
	return template.HTML(rendered), nil
}
