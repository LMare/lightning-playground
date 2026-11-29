package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const walletCreatePath = "/api/v1/lightning/wallet/create"

// seedWords is the fixed 24-word list returned by the mocked GenSeed.
func seedWords() []string {
	words := make([]string, 24)
	for i := range words {
		words[i] = fmt.Sprintf("word%02d", i)
	}
	return words
}

func createForm(password, confirm string) url.Values {
	return url.Values{"id": {"lnd-0"}, "password": {password}, "confirm": {confirm}}
}

// rowHTML returns the full <tr>...</tr> of the node row with the given id (opening tag and its
// <td> children included), so the rendered wallet label can be inspected.
func rowHTML(body, id string) string {
	re := regexp.MustCompile(`(?s)<tr[^<>]*data-id="` + regexp.QuoteMeta(id) + `"[^<>]*>.*?</tr>`)
	return re.FindString(body)
}

// mockWalletCreation stubs GenSeed and InitWallet for a successful creation, and the follow that
// starts right after (SubscribeState/GetInfo), so the background goroutine ends quickly.
func mockWalletCreation(h *testsupport.TestHarness, words []string) {
	h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: words}, nil)
	h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(&lnrpc.InitWalletResponse{}, nil)
	mockFollowSucceedsImmediately(h)
}

// case 1
func TestCreateWallet_Success_HTMX(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_NON_EXISTING)
	words := seedWords()
	var sent *lnrpc.InitWalletRequest
	h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: words}, nil)
	h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.MatchedBy(func(r *lnrpc.InitWalletRequest) bool {
		sent = r
		return true
	})).Return(&lnrpc.InitWalletResponse{AdminMacaroon: []byte("admin")}, nil)
	mockFollowSucceedsImmediately(h)

	rr := doHTMX(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "wallet-created", rr.Header().Get("HX-Trigger"))
	assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")

	doc := parseHTML(t, rr.Body.String())
	dialog := one(t, doc, withID("wallet-seed-dialog"), "#wallet-seed-dialog")
	assert.Equal(t, "dialog", dialog.Data)
	assert.Equal(t, "false", valueOf(dialog, "hx-history"))
	_, hasAutoOpen := attribute(dialog, "data-auto-open")
	assert.True(t, hasAutoOpen, "the seed dialog must open itself")
	_, hasRemoveOnClose := attribute(dialog, "data-remove-on-close")
	assert.True(t, hasRemoveOnClose, "the seed dialog must remove itself once closed")
	assertLabelledByHeading(t, doc, dialog)

	list := one(t, doc, withID("wallet-seed-words"), "#wallet-seed-words")
	items := elementsWhere(list, withTag("li"))
	require.Len(t, items, 24)
	for i, item := range items {
		assert.Equal(t, words[i], strings.TrimSpace(textOf(item)), "word %d", i)
	}

	require.NotNil(t, sent)
	assert.Equal(t, pwd, string(sent.WalletPassword))
	assert.Equal(t, words, sent.CipherSeedMnemonic)
	assert.False(t, sent.StatelessInit)
}

// case 2
func TestCreateWallet_Success_JSON(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_NON_EXISTING)
	words := seedWords()
	mockWalletCreation(h, words)

	rr := doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
	assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
	var got struct {
		Mnemonic []string `json:"mnemonic"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	assert.Equal(t, words, got.Mnemonic)
}

// case 3: validation, 400 with no GenSeed/InitWallet call, in both HTMX and JSON.
func TestCreateWallet_Validation(t *testing.T) {
	cases := map[string]struct {
		path string
		form url.Values
	}{
		"missing password":    {walletCreatePath, url.Values{"id": {"lnd-0"}, "confirm": {pwd}}},
		"7-byte password":     {walletCreatePath, url.Values{"id": {"lnd-0"}, "password": {"short12"}, "confirm": {"short12"}}},
		"confirm mismatch":    {walletCreatePath, url.Values{"id": {"lnd-0"}, "password": {pwd}, "confirm": {pwd + "x"}}},
		"missing id":          {walletCreatePath, url.Values{"password": {pwd}, "confirm": {pwd}}},
		"invalid id":          {walletCreatePath, url.Values{"id": {"../x"}, "password": {pwd}, "confirm": {pwd}}},
		"query-only password": {walletCreatePath + "?password=" + pwd + "&confirm=" + pwd, url.Values{"id": {"lnd-0"}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()

			htmx := doHTMX(h, http.MethodPost, c.path, c.form)
			assert.Contains(t, htmx.Body.String(), "❌", name)

			plain := doPlain(h, http.MethodPost, c.path, c.form)
			assert.Equal(t, http.StatusBadRequest, plain.Code, name)

			h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "GenSeed", mock.Anything, mock.Anything)
			h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
		})
	}
}

// case 4: a state other than non_existing is an "already exists" 400, and a GetState error is a 500.
func TestCreateWallet_AlreadyExistsOrUnreachable(t *testing.T) {
	t.Run("locked", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_LOCKED)

		rr := doHTMX(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))
		assert.Contains(t, rr.Body.String(), "❌")
		assert.Equal(t, http.StatusBadRequest, doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)).Code)
		h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
	})
	t.Run("server_active", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_SERVER_ACTIVE)

		rr := doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))
		assert.Equal(t, http.StatusBadRequest, rr.Code)
		h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
	})
	t.Run("unreachable (GetState error)", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("connection refused"))

		rr := doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))
		assert.Equal(t, http.StatusInternalServerError, rr.Code)
		h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
	})
}

// case 5: LND InitWallet error mapping.
func TestCreateWallet_InitWalletErrorMapping(t *testing.T) {
	t.Run("already exists", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_NON_EXISTING)
		h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: seedWords()}, nil)
		h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unknown, "wallet already exists"))

		rr := doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))
		assert.Equal(t, http.StatusBadRequest, rr.Code)
	})
	t.Run("other error", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_NON_EXISTING)
		h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: seedWords()}, nil)
		h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, status.Error(codes.Unavailable, "connection refused"))

		rr := doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd))
		assert.Equal(t, http.StatusInternalServerError, rr.Code)
	})
}

// case 6: the password and the seed words never reach the logs, the password never reaches the
// response, and GET is not allowed.
func TestCreateWallet_SecretsNeverLeak(t *testing.T) {
	words := seedWords()
	scenarios := map[string]func(h *testsupport.TestHarness){
		"success": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_NON_EXISTING)
			mockWalletCreation(h, words)
		},
		"already exists": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_LOCKED)
		},
		"lnd error": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_NON_EXISTING)
			h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: words}, nil)
			h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, errors.New("boom"))
		},
		"unreachable": func(h *testsupport.TestHarness) {
			h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("down"))
		},
	}
	for name, setup := range scenarios {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			setup(h)
			var body string
			out := captureOutput(t, func() {
				body = doHTMX(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)).Body.String()
				body += doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)).Body.String()
			})
			assert.NotContains(t, out, pwd, name)
			assert.NotContains(t, body, pwd, name)
			for _, w := range words {
				assert.NotContains(t, out, w, "%s: word %s must never be logged", name, w)
			}
		})
	}
}

func TestCreateWallet_MethodNotAllowed(t *testing.T) {
	h := testsupport.NewTestHarness()

	rr := doPlain(h, http.MethodGet, walletCreatePath, nil)

	assert.Equal(t, http.StatusMethodNotAllowed, rr.Code)
}

// every create-wallet response, success or failure, must never be cached.
func TestCreateWallet_CacheControlNeverCaches(t *testing.T) {
	check := func(t *testing.T, rr *httptest.ResponseRecorder) {
		assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	}
	t.Run("validation", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		check(t, doPlain(h, http.MethodPost, walletCreatePath, url.Values{"id": {"lnd-0"}}))
	})
	t.Run("already exists", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_LOCKED)
		check(t, doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)))
	})
	t.Run("unreachable", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("down"))
		check(t, doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)))
	})
	t.Run("success", func(t *testing.T) {
		h := testsupport.NewTestHarness()
		stateIs(h, lnrpc.WalletState_NON_EXISTING)
		mockWalletCreation(h, seedWords())
		check(t, doPlain(h, http.MethodPost, walletCreatePath, createForm(pwd, pwd)))
	})
}

// case 7: the node list shows "No wallet" with a create-wallet button, and the node page carries
// the create-wallet dialog, wired to the right target, with accessible, validated fields.
func TestNodeList_NoWalletRowHasACreateWalletButton(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.MockNodeRepo.On("GetNodesIds").Return([]string{"lnd-0"}, nil)
	stateIs(h, lnrpc.WalletState_NON_EXISTING)

	body := doHTMX(h, http.MethodGet, "/api/v1/lightning/nodes", nil).Body.String()

	row := rowHTML(body, "lnd-0")
	assert.Contains(t, row, `data-wallet-state="non_existing"`)
	assert.Contains(t, row, "No wallet", "the row shows the wallet label to the user")
	create := tagContaining(body, `data-create-wallet-id="lnd-0"`)
	assert.NotEmpty(t, create, "a node without a wallet has a create-wallet button")
}

func TestNodePage_CreateWalletDialog(t *testing.T) {
	h := testsupport.NewTestHarness()

	page := doPlain(h, http.MethodGet, "/node", nil).Body.String()
	doc, err := html.Parse(strings.NewReader(page))
	require.NoError(t, err)

	dialog := one(t, doc, withID("create-wallet-dialog"), "#create-wallet-dialog")
	assert.Equal(t, "dialog", dialog.Data)
	assertLabelledByHeading(t, doc, dialog)

	form := one(t, dialog, withValue("hx-post", walletCreatePath), "create-wallet form")
	assert.Equal(t, "#wallet-seed", valueOf(form, "hx-target"))

	one(t, doc, withID("wallet-seed"), "#wallet-seed")

	for _, id := range []string{"create-wallet-password", "create-wallet-confirm"} {
		field := one(t, dialog, withID(id), "#"+id)
		assert.Equal(t, "password", valueOf(field, "type"))
		assert.Equal(t, "8", valueOf(field, "minlength"))
		_, required := attribute(field, "required")
		assert.True(t, required, "%s is required", id)
		label := one(t, dialog, func(n *html.Node) bool { return n.Data == "label" && valueOf(n, "for") == id }, "label of "+id)
		assert.NotEmpty(t, accessibleName(label), "label of %s", id)
	}
}
