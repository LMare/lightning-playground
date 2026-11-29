package lnd_test

import (
	"context"
	"errors"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const createPassword = "Sup3r-S3cret-Pwd"

func gatewaySeedWords() []string {
	words := make([]string, 24)
	for i := range words {
		words[i] = "word" + string(rune('a'+i))
	}
	return words
}

// wallet-unlock-ux case 8: Create maps the GenSeed words to InitWallet and returns them.
func TestCreate_MapsGenSeedWordsToInitWalletAndReturnsThem(t *testing.T) {
	gw, factory := newGateway()
	words := gatewaySeedWords()
	factory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: words}, nil)
	var sent *lnrpc.InitWalletRequest
	factory.WalletUnlocker.On("InitWallet", mock.Anything, mock.MatchedBy(func(r *lnrpc.InitWalletRequest) bool {
		sent = r
		return true
	})).Return(&lnrpc.InitWalletResponse{AdminMacaroon: []byte("admin")}, nil)

	seed, err := gw.Create(context.Background(), "lnd-0", []byte(createPassword))

	assert.NoError(t, err)
	assert.Equal(t, words, seed.Words())
	if assert.NotNil(t, sent) {
		assert.Equal(t, createPassword, string(sent.WalletPassword))
		assert.Equal(t, words, sent.CipherSeedMnemonic)
		assert.False(t, sent.StatelessInit)
	}
}

// wallet-unlock-ux case 8: the LND error text is mapped to the domain sentinel.
func TestCreate_ErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		grpcErr  error
		sentinel error
	}{
		{"already exists", status.Error(codes.Unknown, "wallet already exists"), domain.ErrWalletAlreadyExists},
		{"other grpc error", status.Error(codes.Unavailable, "connection refused"), nil},
		{"plain error", errors.New("boom"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gw, factory := newGateway()
			factory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: gatewaySeedWords()}, nil)
			factory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, c.grpcErr)

			_, err := gw.Create(context.Background(), "lnd-0", []byte(createPassword))

			assert.Error(t, err)
			if c.sentinel != nil {
				assert.ErrorIs(t, err, c.sentinel)
			} else {
				assert.NotErrorIs(t, err, domain.ErrWalletAlreadyExists)
			}
			assert.NotContains(t, err.Error(), createPassword)
		})
	}
}

// a GenSeed failure must never reach InitWallet.
func TestCreate_GenSeedErrorDoesNotCallInitWallet(t *testing.T) {
	gw, factory := newGateway()
	factory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(nil, errors.New("boom"))

	_, err := gw.Create(context.Background(), "lnd-0", []byte(createPassword))

	assert.Error(t, err)
	factory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
}

func TestCreate_FactoryError(t *testing.T) {
	gw, factory := newGateway()
	factory.Err = errors.New("cannot dial")

	_, err := gw.Create(context.Background(), "lnd-0", []byte(createPassword))

	assert.Error(t, err)
	factory.WalletUnlocker.AssertNotCalled(t, "GenSeed", mock.Anything, mock.Anything)
}

// wallet-unlock-ux case 8: GetWalletState, Unlock, Create and SubscribeState open connections
// without a macaroon; GetInfo keeps it.
func TestUnauthenticatedMethods_OpenWithoutAMacaroon(t *testing.T) {
	gw, factory := newGateway()
	factory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_LOCKED}, nil)
	factory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.Anything).Return(&lnrpc.UnlockWalletResponse{}, nil)
	factory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: gatewaySeedWords()}, nil)
	factory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(&lnrpc.InitWalletResponse{}, nil)
	factory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{}, nil)
	factory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{}, nil)

	_, err := gw.GetWalletState(context.Background(), "lnd-0")
	require.NoError(t, err)
	err = gw.Unlock(context.Background(), "lnd-0", []byte(createPassword))
	require.NoError(t, err)
	_, err = gw.Create(context.Background(), "lnd-0", []byte(createPassword))
	require.NoError(t, err)
	stream, err := gw.SubscribeState(context.Background(), "lnd-0")
	require.NoError(t, err)
	defer stream.Close()
	_, err = gw.GetInfo(context.Background(), "lnd-0")
	require.NoError(t, err)

	require.Len(t, factory.Connections, 5)
	for i, c := range factory.Connections[:4] {
		assert.Empty(t, c.MacaroonPath, "connection %d (unauthenticated method)", i)
	}
	assert.NotEmpty(t, factory.Connections[4].MacaroonPath, "GetInfo keeps the macaroon")
}
