package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// users-admin review 1b, findings F1 and F2: LND quotes a seed word it does not know in its error,
// which must reach neither the logs nor the browser.
func TestSetupNode_LNDErrorQuotingASeedWordIsWithheld(t *testing.T) {
	words := bootstrapWords()
	unknown := func(quoted string) string { return "word " + quoted + " isn't a part of default word list" }
	for name, c := range map[string]struct {
		seed     string
		lndError string
		// reachesLND: the seed is well formed, so it is sent to LND
		reachesLND bool
	}{
		"the LND message":           {strings.Join(words, " "), unknown(words[4]), true},
		"word between punctuation":  {strings.Join(words, " "), `invalid mnemonic: "` + words[4] + `".`, true},
		"word in another case":      {strings.Join(words, " "), unknown(strings.ToUpper(words[4])), true},
		"last word":                 {strings.Join(words, " "), unknown(words[23]), true},
		"seed written with commas":  {strings.Join(words, ", "), unknown(words[0] + ","), false},
		"seed written with periods": {strings.Join(words, ". "), unknown(words[0] + "."), false},
		"seed wrapped in quotes":    {`"` + strings.Join(words, " ") + `"`, unknown(`"` + words[0]), false},
	} {
		t.Run(name, func(t *testing.T) {
			var h *testsupport.TestHarness
			var responses []*httptest.ResponseRecorder

			// the application start is captured too: it reads the seed
			output := captureOutput(t, func() {
				h = setupNodeHarness(lnrpc.WalletState_NON_EXISTING, withBootstrapSeed(c.seed))
				// a badly written seed may be refused before LND sees it
				h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).
					Return(nil, status.Error(codes.Unknown, c.lndError)).Maybe()
				responses = []*httptest.ResponseRecorder{
					doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)),
					doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)),
					doPlain(h, http.MethodGet, setupNodePath, nil),
				}
			})

			assert.GreaterOrEqual(t, responses[0].Code, http.StatusBadRequest)
			assertToast(t, responses[1], "error")
			for _, word := range words {
				assert.NotContains(t, strings.ToLower(output), word, "the seed is logged")
			}
			for _, rr := range responses {
				assertNoSeedWord(t, rr, "response")
				assert.NotContains(t, strings.ToLower(rr.Body.String()), words[0])
				assert.NotContains(t, strings.ToLower(rr.Body.String()), words[4])
			}
			if c.reachesLND {
				h.GrpcFactory.WalletUnlocker.AssertCalled(t, "InitWallet", mock.Anything, mock.Anything)
			}
		})
	}
}

// users-admin review 1b, F1: an LND message made of words that are also in the seed is still
// understood.
func TestSetupNode_ExistingWalletIsRecognisedWithAmbiguousSeedWords(t *testing.T) {
	words := bootstrapWords()
	words[0], words[1], words[2] = "wallet", "already", "exists"
	h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, withBootstrapSeed(strings.Join(words, " ")))
	h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).
		Return(nil, status.Error(codes.Unknown, "wallet already exists"))

	rr := doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd))

	require.Equal(t, http.StatusBadRequest, rr.Code, "an existing wallet is the client's error, not a failure")
}
