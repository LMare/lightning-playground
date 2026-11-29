package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWalletState_IsReady(t *testing.T) {
	tests := map[WalletState]bool{
		WalletNonExisting:    false,
		WalletLocked:         false,
		WalletUnlocked:       false,
		WalletRPCActive:      true,
		WalletServerActive:   true,
		WalletWaitingToStart: false,
		WalletUnknown:        false,
		WalletUnreachable:    false,
		WalletState(""):      false,
	}
	for state, want := range tests {
		assert.Equal(t, want, state.IsReady(), string(state))
	}
}

// wallet-unlock-ux case 15 (part): only a fully active node can be probed with GetInfo.
func TestWalletState_IsFullyActive(t *testing.T) {
	tests := map[WalletState]bool{
		WalletNonExisting:    false,
		WalletLocked:         false,
		WalletUnlocked:       false,
		WalletRPCActive:      false,
		WalletServerActive:   true,
		WalletWaitingToStart: false,
		WalletUnknown:        false,
		WalletUnreachable:    false,
		WalletState(""):      false,
	}
	for state, want := range tests {
		assert.Equal(t, want, state.IsFullyActive(), string(state))
	}
}

// wallet-unlock-ux case 10: password and confirmation rules for a new wallet.
func TestValidateNewWalletPassword(t *testing.T) {
	cases := []struct {
		name              string
		password, confirm []byte
		want              error
	}{
		{"nil password", nil, nil, ErrWalletPasswordRequired},
		{"empty password, confirm set", []byte{}, []byte("Sup3r-S3cret"), ErrWalletPasswordRequired},
		{"7 bytes is too short", []byte("1234567"), []byte("1234567"), ErrWalletPasswordTooShort},
		{"8 bytes is accepted", []byte("12345678"), []byte("12345678"), nil},
		{"confirmation mismatch", []byte("Sup3r-S3cret"), []byte("other-password"), ErrWalletPasswordMismatch},
		{"matching, long enough", []byte("Sup3r-S3cret"), []byte("Sup3r-S3cret"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateNewWalletPassword(c.password, c.confirm)
			if c.want == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, c.want)
			}
		})
	}
}
