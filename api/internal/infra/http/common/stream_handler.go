package common

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
)

// keepAlivePeriod keeps idle streams open (proxies drop silent connections).
const keepAlivePeriod = 25 * time.Second

// singleLine keeps a value on one line: a line break would end the SSE field.
var singleLine = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

type StreamHandler struct{ hub *sse.Hub }

func NewStreamHandler(hub *sse.Hub) *StreamHandler {
	return &StreamHandler{hub: hub}
}

// HandleStreamEvent handles the SSE endpoint: it registers the client (session of the cookie, tab
// of the query) in the hub and writes its notifications until it disconnects. This goroutine is
// the only writer of the response.
func (h *StreamHandler) HandleStreamEvent(response http.ResponseWriter, request *http.Request) {
	flusher := response.(http.Flusher)

	tab := request.URL.Query().Get("tab")
	if !IsAudienceID(tab) {
		tab = "" // the client still gets the notifications of its session
	}

	// registered before the init frame: nothing sent after it can be missed
	notifications, unregister := h.hub.Register(SessionID(request.Context()), tab)
	defer unregister()

	response.Header().Set("Content-Type", "text/event-stream")
	response.Header().Set("Cache-Control", "no-cache")
	response.Header().Set("Connection", "keep-alive")

	fmt.Fprintf(response, "event: init\ndata: SSE initialization\n\n")
	flusher.Flush()

	keepAlive := time.NewTicker(keepAlivePeriod)
	defer keepAlive.Stop()
	for {
		select {
		case n := <-notifications:
			data := template.HTMLEscapeString(n.Data)
			if n.IsToast() {
				rendered, err := RenderNotification(n.Level, n.Code, n.Data)
				if err != nil {
					LogException(err)
					continue
				}
				data = rendered
			}
			fmt.Fprintf(response, "event: %s\ndata: %s\n\n", singleLine.Replace(n.Event), singleLine.Replace(data))
		case <-keepAlive.C:
			fmt.Fprint(response, ": ping\n\n")
		case <-request.Context().Done():
			fmt.Println("SSE client disconnected")
			return
		}
		flusher.Flush()
	}
}
