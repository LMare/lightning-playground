package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// users-admin phase 2: peer labels. Every signed-in account reads them, only the admin writes them.

const (
	labelsPath    = "/api/v1/lightning/peer-labels"
	labelsChanged = "peer-labels-changed"
	// labelOptions is the datalist of the labelled peers, shared by the dialogs of the panel.
	labelOptions = "peer-options"
	labelDialog  = "peer-label-dialog"
)

// public keys of 33 bytes, as LND reports them
var (
	peerA = "02" + strings.Repeat("a1", 15) + strings.Repeat("0f", 17)
	peerB = "03" + strings.Repeat("b2", 15) + strings.Repeat("1e", 17)
	peerC = "02" + strings.Repeat("c3", 15) + strings.Repeat("2d", 17)
)

func labelForm(pubKey, label string) url.Values {
	return url.Values{"pubKey": {pubKey}, "label": {label}}
}

func unlabelForm(pubKey string) url.Values { return url.Values{"pubKey": {pubKey}} }

// setLabel labels a peer as the admin, through the API.
func setLabel(t *testing.T, h *testsupport.TestHarness, pubKey, label string) {
	t.Helper()
	rr := doPlain(h, http.MethodPut, labelsPath, labelForm(pubKey, label))
	require.Equal(t, http.StatusNoContent, rr.Code, "label of %s: %s", pubKey, rr.Body.String())
}

// labelsOf reads the labels as JSON with the session: public key -> label.
func labelsOf(t *testing.T, h *testsupport.TestHarness, cookie *http.Cookie) map[string]string {
	t.Helper()
	rr := send(h, http.MethodGet, labelsPath, nil, withCookies(cookie))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
	var list []map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &list), rr.Body.String())
	require.NotNil(t, list, "an empty list is [], not null")
	labels := map[string]string{}
	for _, item := range list {
		pubKey, _ := item["pubKey"].(string)
		label, _ := item["label"].(string)
		require.NotContains(t, labels, pubKey, "a peer has one label")
		labels[pubKey] = label
	}
	return labels
}

// optionsOf reads the labels as the datalist options htmx loads: option value -> shown label.
func optionsOf(t *testing.T, h *testsupport.TestHarness, cookie *http.Cookie) (map[string]string, *httptest.ResponseRecorder) {
	t.Helper()
	rr := send(h, http.MethodGet, labelsPath, nil, withCookies(cookie), asHTMX())
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
	options := map[string]string{}
	for _, o := range elementsWhere(parseHTML(t, rr.Body.String()), withTag("option")) {
		shown, ok := attribute(o, "label")
		if !ok {
			shown = textOf(o)
		}
		value := valueOf(o, "value")
		require.NotContains(t, options, value, "a peer is offered once")
		options[value] = strings.TrimSpace(shown)
	}
	return options, rr
}

// mockPeerChannels gives the node an open channel with peerA, one with peerB and a pending one with
// peerC.
func mockPeerChannels(h *testsupport.TestHarness) {
	h.GrpcFactory.Lightning.On("ListChannels", mock.Anything, mock.Anything).Return(&lnrpc.ListChannelsResponse{Channels: []*lnrpc.Channel{
		{ChannelPoint: chTx1 + ":0", RemotePubkey: peerA, Capacity: 1000, Active: true},
		{ChannelPoint: chTx2 + ":1", RemotePubkey: peerB, Capacity: 2000, Active: true},
	}}, nil)
	h.GrpcFactory.Lightning.On("PendingChannels", mock.Anything, mock.Anything).Return(&lnrpc.PendingChannelsResponse{
		PendingOpenChannels: []*lnrpc.PendingChannelsResponse_PendingOpenChannel{{Channel: &lnrpc.PendingChannelsResponse_PendingChannel{
			RemoteNodePub: peerC, ChannelPoint: chTx3 + ":2", Capacity: 300,
		}}},
	}, nil)
}

// channelLabels reads the channel list as JSON: remote public key -> peerLabel.
func channelLabels(t *testing.T, h *testsupport.TestHarness, node string, cookie *http.Cookie) map[string]string {
	t.Helper()
	rr := send(h, http.MethodGet, channelsPath+"?id="+node, nil, withCookies(cookie))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var channels []map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &channels))
	labels := map[string]string{}
	for _, c := range channels {
		pubKey, _ := c["remotePubKey"].(string)
		label, present := c["peerLabel"].(string)
		assert.True(t, present, "every channel has a string peerLabel, empty without a label: %v", c)
		labels[pubKey] = label
	}
	return labels
}

// peerCells reads the channel list as HTML: the row header of each peer, by its full public key.
func peerCells(t *testing.T, h *testsupport.TestHarness, node string, cookie *http.Cookie) (map[string]*html.Node, string) {
	t.Helper()
	rr := send(h, http.MethodGet, channelsPath+"?id="+node, nil, withCookies(cookie), asHTMX())
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	// table rows only parse inside a table body
	tbody := &html.Node{Type: html.ElementNode, Data: "tbody", DataAtom: atom.Tbody}
	nodes, err := html.ParseFragment(strings.NewReader(rr.Body.String()), tbody)
	require.NoError(t, err)
	for _, n := range nodes {
		tbody.AppendChild(n)
	}
	cells := map[string]*html.Node{}
	for _, th := range elementsWhere(tbody, withTag("th")) {
		assert.Equal(t, "row", valueOf(th, "scope"))
		cells[valueOf(th, "title")] = th
	}
	return cells, rr.Body.String()
}

// assertUnlabelled checks a peer shown by its shortened public key.
func assertUnlabelled(t *testing.T, cells map[string]*html.Node, pubKey string) {
	t.Helper()
	require.Contains(t, cells, pubKey, "the public key stays in the title")
	text := textOf(cells[pubKey])
	assert.Contains(t, text, pubKey[:8])
	assert.Contains(t, text, pubKey[len(pubKey)-8:])
}

func assertLabelled(t *testing.T, cells map[string]*html.Node, pubKey, label string) {
	t.Helper()
	require.Contains(t, cells, pubKey, "the public key stays in the title")
	assert.Contains(t, textOf(cells[pubKey]), label)
}

func TestPeerLabels_EmptyList(t *testing.T) {
	h := testsupport.NewTestHarness()

	assert.Empty(t, labelsOf(t, h, h.AdminCookie()))
	options, _ := optionsOf(t, h, h.AdminCookie())
	assert.Empty(t, options)
}

func TestPeerLabels_AdminLabelsReplacesAndRemovesAPeer(t *testing.T) {
	h := testsupport.NewTestHarness()
	admin := h.AdminCookie()

	setLabel(t, h, peerA, "Alice")
	setLabel(t, h, peerB, "Bob's node")

	assert.Equal(t, map[string]string{peerA: "Alice", peerB: "Bob's node"}, labelsOf(t, h, admin))
	options, _ := optionsOf(t, h, admin)
	assert.Equal(t, map[string]string{peerA: "Alice", peerB: "Bob's node"}, options, "datalist values")

	// the key is case insensitive and the label trimmed: this replaces, it does not add
	setLabel(t, h, strings.ToUpper(peerA), "  Carol  ")

	assert.Equal(t, map[string]string{peerA: "Carol", peerB: "Bob's node"}, labelsOf(t, h, admin))

	rr := doPlain(h, http.MethodDelete, labelsPath, unlabelForm(strings.ToUpper(peerA)))

	assert.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	assert.Equal(t, map[string]string{peerB: "Bob's node"}, labelsOf(t, h, admin))

	// removing a label that does not exist is not an error
	again := doPlain(h, http.MethodDelete, labelsPath, unlabelForm(peerA))

	assert.Equal(t, http.StatusNoContent, again.Code, again.Body.String())
	assert.Equal(t, map[string]string{peerB: "Bob's node"}, labelsOf(t, h, admin))
	assert.Empty(t, h.GrpcFactory.Connections, "labels belong to the application: no node is reached")
}

// htmx sends the fields of a DELETE in its body.
func TestPeerLabels_HTMXChangesNotifyAndRefresh(t *testing.T) {
	h := testsupport.NewTestHarness()

	put := doHTMX(h, http.MethodPut, labelsPath, labelForm(peerA, "Alice"))

	assertToast(t, put, "success")
	assert.Equal(t, labelsChanged, put.Header().Get("HX-Trigger"))
	assert.Equal(t, map[string]string{peerA: "Alice"}, labelsOf(t, h, h.AdminCookie()))

	del := doHTMX(h, http.MethodDelete, labelsPath, unlabelForm(peerA))

	assertToast(t, del, "success")
	assert.Equal(t, labelsChanged, del.Header().Get("HX-Trigger"))
	assert.Empty(t, labelsOf(t, h, h.AdminCookie()))

	// without htmx there is nothing to refresh
	plain := doPlain(h, http.MethodPut, labelsPath, labelForm(peerA, "Alice"))
	assert.Equal(t, http.StatusNoContent, plain.Code)
	assert.Empty(t, plain.Header().Get("HX-Trigger"))
}

// The boundaries of the rules are covered by the domain tests.
func TestPeerLabels_InvalidInputIsRejected(t *testing.T) {
	badKeys := map[string]string{
		"missing":   "",
		"too short": peerA[:64],
		"too long":  peerA + "ab",
		"not hex":   peerA[:65] + "z",
		"peer URI":  peerA + "@lnd-1:9735",
	}
	badLabels := map[string]string{
		"missing":           "",
		"blank":             "   ",
		"too long":          strings.Repeat("x", 65),
		"control character": "Ali\nce",
		"NUL":               "Ali\x00ce",
	}
	var cases []struct {
		name, cause string
		route       appRoute
	}
	add := func(name, cause, method string, form url.Values) {
		cases = append(cases, struct {
			name, cause string
			route       appRoute
		}{name, cause, appRoute{method, labelsPath, form}})
	}
	for name, key := range badKeys {
		add("label a key "+name, "key", http.MethodPut, labelForm(key, "Mallory"))
		add("unlabel a key "+name, "key", http.MethodDelete, unlabelForm(key))
	}
	for name, label := range badLabels {
		add("label "+name, "label", http.MethodPut, labelForm(peerA, label))
		add("new label "+name, "label", http.MethodPut, labelForm(peerB, label))
	}

	messages := map[string]map[string]bool{"key": {}, "label": {}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			setLabel(t, h, peerA, "Alice")

			messages[c.cause][assertRejected(t, h, c.route, h.AdminCookie())] = true

			htmx := doHTMX(h, c.route.method, c.route.path, c.route.form)
			assert.Empty(t, htmx.Header().Get("HX-Trigger"))
			plain := doPlain(h, c.route.method, c.route.path, c.route.form)
			assert.Equal(t, http.StatusBadRequest, plain.Code)
			assert.Equal(t, map[string]string{peerA: "Alice"}, labelsOf(t, h, h.AdminCookie()), "nothing changed")
		})
	}
	// readable: a refused key and a refused label are not explained the same way
	for message := range messages["key"] {
		assert.NotContains(t, messages["label"], message)
	}
}

// users-admin Q8: every signed-in user reads the labels.
func TestPeerLabels_EveryUserReadsThem(t *testing.T) {
	for _, ownNode := range []string{"lnd-1", ""} {
		t.Run("node="+ownNode, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			setLabel(t, h, peerA, "Alice")
			user := h.LoginAs(accountdomain.RoleUser, ownNode)

			assert.Equal(t, map[string]string{peerA: "Alice"}, labelsOf(t, h, user))
			options, _ := optionsOf(t, h, user)
			assert.Equal(t, map[string]string{peerA: "Alice"}, options)
			assert.Empty(t, h.GrpcFactory.Connections)
		})
	}
}

// users-admin Q8: only the admin writes them.
func TestPeerLabels_UsersCannotChangeThem(t *testing.T) {
	for _, ownNode := range []string{"lnd-1", ""} {
		for kind, options := range clientKinds {
			t.Run(kind+" node="+ownNode, func(t *testing.T) {
				h := testsupport.NewTestHarness()
				setLabel(t, h, peerA, "Alice")
				user := h.LoginAs(accountdomain.RoleUser, ownNode)

				for _, r := range []appRoute{
					{http.MethodPut, labelsPath, labelForm(peerA, "Mallory")},
					{http.MethodPut, labelsPath, labelForm(peerB, "Mallory")},
					{http.MethodDelete, labelsPath, unlabelForm(peerA)},
				} {
					rr := send(h, r.method, r.path, r.form, append(options, withCookies(user))...)

					assert.Equal(t, http.StatusForbidden, rr.Code, r.name())
					assert.Empty(t, rr.Header().Get("HX-Trigger"), r.name())
				}
				assert.Equal(t, map[string]string{peerA: "Alice"}, labelsOf(t, h, h.AdminCookie()))
			})
		}
	}
}

func TestPeerLabels_ChannelListShowsThem(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPeerChannels(h)
	admin := h.AdminCookie()

	assert.Equal(t, map[string]string{peerA: "", peerB: "", peerC: ""}, channelLabels(t, h, "lnd-0", admin))
	cells, _ := peerCells(t, h, "lnd-0", admin)
	for _, pubKey := range []string{peerA, peerB, peerC} {
		assertUnlabelled(t, cells, pubKey)
	}

	setLabel(t, h, strings.ToUpper(peerA), "Alice")
	setLabel(t, h, peerC, "Carol") // a pending channel

	assert.Equal(t, map[string]string{peerA: "Alice", peerB: "", peerC: "Carol"}, channelLabels(t, h, "lnd-0", admin))
	cells, _ = peerCells(t, h, "lnd-0", admin)
	require.Len(t, cells, 3)
	assertLabelled(t, cells, peerA, "Alice")
	assertUnlabelled(t, cells, peerB)
	assertLabelled(t, cells, peerC, "Carol")

	require.Equal(t, http.StatusNoContent, doPlain(h, http.MethodDelete, labelsPath, unlabelForm(peerA)).Code)

	assert.Equal(t, "", channelLabels(t, h, "lnd-0", admin)[peerA])
	cells, _ = peerCells(t, h, "lnd-0", admin)
	assertUnlabelled(t, cells, peerA)
}

// users-admin Q8: a user sees on their node the labels the admin set.
func TestPeerLabels_UserSeesThemOnTheirChannels(t *testing.T) {
	h := testsupport.NewTestHarness()
	mockPeerChannels(h)
	newBakery(h) // a user reaches their node with a baked macaroon
	setLabel(t, h, peerB, "Bob")
	user := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	assert.Equal(t, "Bob", channelLabels(t, h, "lnd-1", user)[peerB])
	cells, _ := peerCells(t, h, "lnd-1", user)
	assertLabelled(t, cells, peerB, "Bob")
}

func TestPeerLabels_AreEscapedInHTML(t *testing.T) {
	for name, label := range map[string]string{
		"script":             `<script>alert(1)</script>`,
		"breaks attributes":  `"><img src=x onerror=alert(1)>`,
		"single quote break": `' autofocus onfocus='alert(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			mockPeerChannels(h)
			setLabel(t, h, peerA, label)
			admin := h.AdminCookie()

			// JSON carries the label as it is
			assert.Equal(t, label, labelsOf(t, h, admin)[peerA])
			assert.Equal(t, label, channelLabels(t, h, "lnd-0", admin)[peerA])

			// HTML shows it as text
			cells, channels := peerCells(t, h, "lnd-0", admin)
			assertLabelled(t, cells, peerA, label)
			options, optionsResponse := optionsOf(t, h, admin)
			assert.Equal(t, label, options[peerA])
			for what, body := range map[string]string{"channels": channels, "options": optionsResponse.Body.String()} {
				parsed := elementsWhere(parseDocument(t, "<table><tbody>"+body+"</tbody></table>"), func(n *html.Node) bool {
					_, onError := attribute(n, "onerror")
					_, onFocus := attribute(n, "onfocus")
					return n.Data == "script" || n.Data == "img" || onError || onFocus
				})
				assert.Empty(t, parsed, "%s: the label must not become markup", what)
				assert.NotContains(t, body, "<script", what)
				assert.NotContains(t, body, "<img", what)
			}
		})
	}
}

// usablePanel is the panel of a usable node as the session sees it.
func usablePanel(t *testing.T, h *testsupport.TestHarness, node string, cookie *http.Cookie) *html.Node {
	t.Helper()
	rr := send(h, http.MethodGet, "/node/panel?id="+node, nil, withCookies(cookie), asHTMX())
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	panel := parseHTML(t, rr.Body.String())
	one(t, panel, withID("table-channels-body"), "the panel of a usable node")
	return panel
}

// assertLabelsOnPanel checks what every signed-in account gets: the channel list refreshed on a
// label change, and the labelled peers offered when opening a channel.
func assertLabelsOnPanel(t *testing.T, panel *html.Node) {
	t.Helper()
	channels := one(t, panel, withID("table-channels-body"), "#table-channels-body")
	assert.Contains(t, commaList(valueOf(channels, "hx-trigger")), labelsChanged+" from:body")

	options := one(t, panel, withID(labelOptions), "#"+labelOptions)
	assert.Equal(t, "datalist", options.Data)
	assert.Equal(t, labelsPath, valueOf(options, "hx-get"))
	triggers := commaList(valueOf(options, "hx-trigger"))
	assert.Contains(t, triggers, "load")
	assert.Contains(t, triggers, labelsChanged+" from:body")
	// said on the element: a surrounding form would pass its own target and swap down to it
	assert.Equal(t, "this", valueOf(options, "hx-target"))
	assert.Equal(t, "innerHTML", valueOf(options, "hx-swap"))

	channelDialog := one(t, panel, withID("channel-dialog"), "#channel-dialog")
	pubKey := one(t, channelDialog, withValue("name", "pubKey"), "public key of the new channel")
	assert.Equal(t, labelOptions, valueOf(pubKey, "list"))
}

func TestPeerLabels_AdminPanelEditsThem(t *testing.T) {
	h := testsupport.NewTestHarness()
	readyNodes(h)

	for _, node := range []string{"lnd-0", "lnd-1"} {
		t.Run(node, func(t *testing.T) {
			panel := usablePanel(t, h, node, h.AdminCookie())

			assertLabelsOnPanel(t, panel)

			channels := sectionOf(one(t, panel, withID("table-channels-body"), "#table-channels-body"))
			require.NotNil(t, channels)
			opener := one(t, panel, withValue("data-open-dialog", labelDialog), "opener of "+labelDialog)
			assert.Equal(t, "button", opener.Data)
			assert.Equal(t, "button", valueOf(opener, "type"))
			assert.Equal(t, "dialog", valueOf(opener, "aria-haspopup"))
			assert.NotEmpty(t, accessibleName(opener))
			assert.True(t, isInside(opener, channels), "the opener belongs to the channels section")

			dialog := one(t, panel, withID(labelDialog), "#"+labelDialog)
			require.Equal(t, "dialog", dialog.Data)
			assertLabelledByHeading(t, panel, dialog)

			form := one(t, dialog, withValue("hx-put", labelsPath), "form setting a label")
			require.Equal(t, "form", form.Data)
			assert.Equal(t, "none", valueOf(form, "hx-swap"))
			fields := map[string]*html.Node{}
			for _, name := range []string{"pubKey", "label"} {
				field := one(t, form, withValue("name", name), "field "+name)
				fields[name] = field
				id := valueOf(field, "id")
				require.NotEmpty(t, id, "%s needs an id", name)
				one(t, panel, withValue("id", id), "id "+id+" must be unique")
				fieldLabel := one(t, dialog, func(n *html.Node) bool { return n.Data == "label" && valueOf(n, "for") == id }, "label of "+id)
				assert.NotEmpty(t, accessibleName(fieldLabel))
				_, required := attribute(field, "required")
				assert.True(t, required, "%s is required", name)
			}
			assert.Equal(t, labelOptions, valueOf(fields["pubKey"], "list"), "an already labelled peer can be picked")
			assert.Equal(t, "64", valueOf(fields["label"], "maxlength"))
			assert.NotEmpty(t, elementsWhere(form, func(n *html.Node) bool {
				kind, typed := attribute(n, "type")
				return n.Data == "button" && (!typed || kind == "submit")
			}), "a submit button")

			// inside the form, so that htmx sends its public key
			remove := one(t, form, withValue("hx-delete", labelsPath), "control removing a label")
			assert.Equal(t, "button", remove.Data)
			assert.Equal(t, "button", valueOf(remove, "type"), "removing does not submit the form")
			assert.NotEmpty(t, accessibleName(remove))
		})
	}
}

func TestPeerLabels_UserPanelOnlyOffersThem(t *testing.T) {
	h := testsupport.NewTestHarness()
	readyNodes(h)
	newBakery(h)
	user := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	panel := usablePanel(t, h, "lnd-1", user)

	assertLabelsOnPanel(t, panel)
	for _, attributeName := range []string{"hx-put", "hx-delete"} {
		assert.Empty(t, elementsWhere(panel, withValue(attributeName, labelsPath)), "no %s control for a user", attributeName)
	}
	assert.Empty(t, elementsWhere(panel, withValue("data-open-dialog", labelDialog)), "no opener for a user")
}
