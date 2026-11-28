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

// htmx saves and restores only the inside of the hx-history-elt element (<body> when none is
// declared), history cache shared by all tabs. The stream and its tab id must stay out of it, else
// back/forward would connect the stream with another tab id than the one of <body hx-headers> and
// the tab would silently stop receiving its notifications. The menu and the page must stay in it.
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
		})
	}
}
