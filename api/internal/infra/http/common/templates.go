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
	Message string
}

// newNotificationView falls back to info on an empty or unknown level.
func newNotificationView(level sse.Level, message string) notificationView {
	switch level {
	case sse.LevelSuccess, sse.LevelError:
	default:
		level = sse.LevelInfo
	}
	return notificationView{Level: string(level), Message: message}
}

// RenderNotification renders the message, escaped, as a notification of the level.
func RenderNotification(level sse.Level, message string) (string, error) {
	var out strings.Builder
	if err := messageTemplates.ExecuteTemplate(&out, "notification", newNotificationView(level, message)); err != nil {
		return "", exception.NewError("Failed to render a notification", err)
	}
	return out.String(), nil
}
