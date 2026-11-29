package integration

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

var headingRe = regexp.MustCompile(`^h[1-6]$`)

// panelOf renders the panel of lnd-0, usable (server_active with a successful GetInfo): the
// panel now makes one status read (GetAvailability) before deciding which content to render.
func panelOf(t *testing.T) *html.Node {
	t.Helper()
	h := testsupport.NewTestHarness()
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_SERVER_ACTIVE}, nil)
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{}, nil)
	rr := doHTMX(h, http.MethodGet, "/node/panel?id=lnd-0", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	return parseHTML(t, rr.Body.String())
}

// one returns the only element under root that matches.
func one(t *testing.T, root *html.Node, match func(*html.Node) bool, what string) *html.Node {
	t.Helper()
	found := elementsWhere(root, match)
	require.Len(t, found, 1, "%s", what)
	return found[0]
}

func isLabelledSection(n *html.Node) bool {
	return n.Data == "section" && valueOf(n, "aria-labelledby") != ""
}

// sectionOf returns the closest labelled section around n, nil when there is none.
func sectionOf(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && isLabelledSection(p) {
			return p
		}
	}
	return nil
}

func isInside(n, ancestor *html.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p == ancestor {
			return true
		}
	}
	return false
}

// assertLabelledByHeading checks that n is named by a heading it contains.
func assertLabelledByHeading(t *testing.T, root, n *html.Node) {
	t.Helper()
	id := valueOf(n, "aria-labelledby")
	require.NotEmpty(t, id, "<%s> needs aria-labelledby", n.Data)
	heading := one(t, root, withValue("id", id), "id "+id+" referenced by aria-labelledby")
	assert.Regexp(t, headingRe, heading.Data, "#%s must be a heading", id)
	assert.NotEmpty(t, strings.TrimSpace(textOf(heading)), "#%s names its <%s>", id, n.Data)
	assert.True(t, isInside(heading, n), "#%s must be the heading of its own <%s>", id, n.Data)
}

// accessibleName is the aria-label, else the text that is not hidden from assistive technologies.
func accessibleName(n *html.Node) string {
	if label := strings.TrimSpace(valueOf(n, "aria-label")); label != "" {
		return label
	}
	var visible func(*html.Node) string
	visible = func(n *html.Node) string {
		if n.Type == html.TextNode {
			return n.Data
		}
		if valueOf(n, "aria-hidden") == "true" {
			return ""
		}
		var b strings.Builder
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			b.WriteString(visible(child))
		}
		return b.String()
	}
	return strings.TrimSpace(visible(n))
}

// refonte-ihm case 10: the panel is grouped in four named sections.
func TestPanel_SectionsAreNamedAndGroupTheContent(t *testing.T) {
	panel := panelOf(t)

	sections := elementsWhere(panel, isLabelledSection)
	require.NotEmpty(t, sections)
	for _, section := range sections {
		assertLabelledByHeading(t, panel, section)
	}

	groups := map[string][]func(*html.Node) bool{
		"node": {
			withID("node-data"),
			withValue("hx-get", "/api/v1/lightning/uri?id=lnd-0"),
		},
		"balance": {
			withValue("hx-get", "/api/v1/lightning/balance?id=lnd-0"),
			withID("balance-refresh"),
		},
		"channels": {
			withID("table-channels-body"),
		},
		"payments": {
			withID("invoice-form"),
			withID("invoice-display"),
			withID("invoice-result"),
			withID("invoice-pay"),
		},
	}
	owners := map[*html.Node]string{}
	for name, matches := range groups {
		var section *html.Node
		for i, match := range matches {
			element := one(t, panel, match, name+" content")
			got := sectionOf(element)
			require.NotNil(t, got, "%s content %d must be in a section", name, i)
			if section == nil {
				section = got
			}
			assert.Same(t, section, got, "%s content %d must be in the %s section", name, i, name)
		}
		if other, taken := owners[section]; taken {
			assert.Fail(t, "sections must be distinct", "%s and %s share a section", name, other)
		}
		owners[section] = name
	}

	assert.Equal(t, "/api/v1/lightning/nodeInfo?id=lnd-0", valueOf(one(t, panel, withID("node-data"), "#node-data"), "hx-get"))
}

// refonte-ihm case 11: the channel list has the buttons that open the two popups.
func TestPanel_DialogOpenersAreNextToTheChannels(t *testing.T) {
	panel := panelOf(t)
	channels := sectionOf(one(t, panel, withID("table-channels-body"), "#table-channels-body"))
	require.NotNil(t, channels, "the channel list must be in a section")

	for _, dialog := range []string{"channel-dialog", "peer-dialog"} {
		t.Run(dialog, func(t *testing.T) {
			opener := one(t, panel, withValue("data-open-dialog", dialog), "opener of "+dialog)

			assert.Equal(t, "button", opener.Data)
			assert.Equal(t, "button", valueOf(opener, "type"))
			assert.Equal(t, "dialog", valueOf(opener, "aria-haspopup"))
			assert.NotEmpty(t, accessibleName(opener))
			assert.True(t, isInside(opener, channels), "the opener belongs to the channels section")
			assert.Equal(t, "dialog", one(t, panel, withID(dialog), "#"+dialog).Data)
		})
	}
}

// refonte-ihm case 12: each popup is named and holds its form, bound to the node.
func TestPanel_DialogsHoldTheirForms(t *testing.T) {
	dialogs := []struct {
		id, path string
		fields   []string
	}{
		{"channel-dialog", "/api/v1/lightning/channel", []string{"pubKey", "amount"}},
		{"peer-dialog", "/api/v1/lightning/peer", []string{"uri"}},
	}
	for _, d := range dialogs {
		t.Run(d.id, func(t *testing.T) {
			panel := panelOf(t)
			dialog := one(t, panel, withID(d.id), "#"+d.id)
			require.Equal(t, "dialog", dialog.Data)
			assertLabelledByHeading(t, panel, dialog)

			form := one(t, dialog, withValue("hx-post", d.path), "form posting to "+d.path)
			require.Equal(t, "form", form.Data)
			// the answer is a notification only: swapping it into the form would empty it
			assert.Equal(t, "none", valueOf(form, "hx-swap"))

			hidden := one(t, form, withValue("name", "id"), "node id field")
			assert.Equal(t, "hidden", valueOf(hidden, "type"))
			assert.Equal(t, "lnd-0", valueOf(hidden, "value"))

			for _, name := range d.fields {
				field := one(t, form, withValue("name", name), "field "+name)
				assert.Equal(t, name, valueOf(field, "id"))
			}

			visible := elementsWhere(dialog, func(n *html.Node) bool {
				switch n.Data {
				case "textarea", "select":
					return true
				case "input":
					kind := valueOf(n, "type")
					return kind != "hidden" && kind != "submit" && kind != "button"
				}
				return false
			})
			require.NotEmpty(t, visible, "the fields of the form")
			for _, field := range visible {
				id := valueOf(field, "id")
				require.NotEmpty(t, id, "a visible field needs an id")
				one(t, panel, withValue("id", id), "id "+id+" must be unique")
				label := one(t, dialog, func(n *html.Node) bool { return n.Data == "label" && valueOf(n, "for") == id }, "label of "+id)
				assert.NotEmpty(t, accessibleName(label), "label of %s", id)
				_, required := attribute(field, "required")
				assert.True(t, required, "%s is required", id)
			}

			assert.NotEmpty(t, elementsWhere(form, func(n *html.Node) bool {
				kind, typed := attribute(n, "type")
				return (n.Data == "button" && (!typed || kind == "submit")) || (n.Data == "input" && kind == "submit")
			}), "a submit button")
			assert.NotEmpty(t, elementsWhere(dialog, func(n *html.Node) bool {
				return n.Data == "button" && valueOf(n, "type") == "button"
			}), "a cancel button that does not submit")
		})
	}
}

// ui-polish (I12), acceptance case 7: a successful payment clears the invoice field so the next
// one starts blank; a failed one keeps it so it can be replayed without retyping it.
func TestPanel_InvoiceFieldClearsOnlyOnPaymentSucceeded(t *testing.T) {
	field := one(t, panelOf(t), withID("invoice-pay"), "#invoice-pay")

	codes := strings.Fields(valueOf(field, "data-clear-on"))
	assert.Contains(t, codes, "payment-succeeded")
	assert.NotContains(t, codes, "payment-failed")
}

// refonte-ihm case 12: the channel amount keeps its bounds.
func TestPanel_ChannelAmountIsABoundedNumber(t *testing.T) {
	amount := one(t, panelOf(t), withID("amount"), "#amount")

	assert.Equal(t, "number", valueOf(amount, "type"))
	assert.Equal(t, "20000", valueOf(amount, "min"))
}
