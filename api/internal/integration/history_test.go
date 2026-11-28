package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// elementsWhere returns the elements of the tree under root (included) that match.
func elementsWhere(root *html.Node, match func(*html.Node) bool) []*html.Node {
	var found []*html.Node
	if root.Type == html.ElementNode && match(root) {
		found = append(found, root)
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		found = append(found, elementsWhere(child, match)...)
	}
	return found
}

func attribute(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func withAttribute(name string) func(*html.Node) bool {
	return func(n *html.Node) bool {
		_, ok := attribute(n, name)
		return ok
	}
}

func withID(id string) func(*html.Node) bool {
	return func(n *html.Node) bool {
		got, _ := attribute(n, "id")
		return got == id
	}
}

// commaList splits a comma separated attribute value.
func commaList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		items = append(items, strings.TrimSpace(item))
	}
	return items
}

// assertNotificationArea checks the single place where notifications stack: fed by the stream
// (and by the out-of-band answers, by its id), announced, and never part of the history.
func assertNotificationArea(t *testing.T, doc, history *html.Node) {
	t.Helper()
	areas := elementsWhere(doc, withID("notifications"))
	require.Len(t, areas, 1, "exactly one #notifications")
	area := areas[0]

	live, _ := attribute(area, "aria-live")
	assert.Equal(t, "polite", live)
	name, _ := attribute(area, "aria-label")
	if labelledBy, ok := attribute(area, "aria-labelledby"); ok {
		for _, label := range elementsWhere(doc, withID(labelledBy)) {
			name += textOf(label)
		}
	}
	assert.NotEmpty(t, strings.TrimSpace(name), "#notifications has an accessible name")

	swap, _ := attribute(area, "hx-swap")
	assert.Equal(t, "beforeend", swap, "notifications stack")
	events, _ := attribute(area, "sse-swap")
	assert.Subset(t, commaList(events), []string{"message", "error"}, "the events sent by the server")

	inStream := 0
	for _, stream := range elementsWhere(doc, withAttribute("sse-connect")) {
		inStream += len(elementsWhere(stream, withID("notifications")))
	}
	assert.Equal(t, 1, inStream, "#notifications must be inside the sse-connect element")
	assert.Empty(t, elementsWhere(history, withID("notifications")), "no notification may enter the history cache")
}

// htmx saves and restores only the inside of the hx-history-elt element (<body> when none is
// declared), history cache shared by all tabs. The stream and its tab id must stay out of it, else
// back/forward would connect the stream with another tab id than the one of <body hx-headers> and
// the tab would silently stop receiving its notifications. The notifications stay out of it too.
// The menu and the page must stay in it.
func TestTab_StreamAndTabIDAreOutsideTheHtmxHistory(t *testing.T) {
	h := testsupport.NewTestHarness()

	for _, path := range []string{"/", "/hello", "/person", "/node"} {
		t.Run(path, func(t *testing.T) {
			rr := doPlain(h, http.MethodGet, path, nil)
			require.Equal(t, http.StatusOK, rr.Code)
			page := rr.Body.String()
			tabID, _ := tabIDsOf(t, page)
			require.Regexp(t, audienceIDRe, tabID)
			doc, err := html.Parse(strings.NewReader(page))
			require.NoError(t, err)

			histories := elementsWhere(doc, withAttribute("hx-history-elt"))
			require.Len(t, histories, 1, "exactly one element delimits the htmx history")
			history := histories[0]

			require.NotEmpty(t, elementsWhere(doc, withAttribute("sse-connect")))
			assert.Empty(t, elementsWhere(history, withAttribute("sse-connect")), "the stream must be outside the history element")

			var content strings.Builder
			for child := history.FirstChild; child != nil; child = child.NextSibling {
				require.NoError(t, html.Render(&content, child))
			}
			assert.NotContains(t, content.String(), tabID, "no tab id may enter the history cache")

			for _, id := range []string{"menu", "result"} {
				assert.NotEmpty(t, elementsWhere(history, withID(id)), "#%s must be restored by the history", id)
			}
			assertNotificationArea(t, doc, history)
		})
	}
}
