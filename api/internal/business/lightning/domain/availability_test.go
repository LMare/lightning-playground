package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// wallet-unlock-ux case 15: AvailabilityOf maps every (state, rpcAnswers) combination.
func TestAvailabilityOf(t *testing.T) {
	cases := []struct {
		state      WalletState
		rpcAnswers bool
		want       NodeAvailability
	}{
		{WalletServerActive, true, NodeUsable},
		{WalletServerActive, false, NodeStarting},
		{WalletUnlocked, false, NodeStarting},
		{WalletUnlocked, true, NodeStarting},
		{WalletRPCActive, false, NodeStarting},
		{WalletRPCActive, true, NodeStarting},
		{WalletWaitingToStart, false, NodeStarting},
		{WalletWaitingToStart, true, NodeStarting},
		{WalletLocked, false, NodeLocked},
		{WalletLocked, true, NodeLocked},
		{WalletNonExisting, false, NodeNoWallet},
		{WalletNonExisting, true, NodeNoWallet},
		{WalletUnreachable, false, NodeUnreachable},
		{WalletUnknown, false, NodeUnreachable},
	}
	for _, c := range cases {
		name := string(c.state)
		if c.rpcAnswers {
			name += "/rpc-ok"
		} else {
			name += "/rpc-down"
		}
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, AvailabilityOf(c.state, c.rpcAnswers))
		})
	}
}
