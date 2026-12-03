package domain

import (
	"errors"
	"strings"
)

var (
	// ErrNoRecoverySeed is returned when there is no usable configured seed to restore a wallet from.
	ErrNoRecoverySeed = errors.New("no usable recovery seed configured")
	// ErrWalletMustBeRestored is returned when creating a random wallet on a node whose wallet can
	// only be restored from the configured seed.
	ErrWalletMustBeRestored = errors.New("wallet must be restored from the configured seed")
)

// coinbaseMaturity is the number of blocks after which a mining reward can be spent.
const coinbaseMaturity = 100

// BootstrapWallet describes the wallet of the bootstrap node, which receives the mining rewards.
// With a configured seed, the mining address belongs to that seed: the wallet of the node is only
// restored from it, never created at random, even when the seed is malformed. The zero value
// restricts no node.
type BootstrapWallet struct {
	node       NodeID
	configured bool
	seed       RecoverySeed
}

// NewBootstrapWallet reads the configured seed of the node, words separated by any whitespace. An
// empty value means no seed. A malformed one gives ErrInvalidRecoverySeed, along with a wallet that
// still refuses a random creation on the node.
func NewBootstrapWallet(node NodeID, configuredSeed string) (BootstrapWallet, error) {
	wallet := BootstrapWallet{node: node}
	if configuredSeed == "" {
		return wallet, nil
	}
	wallet.configured = true
	seed, err := NewRecoverySeed(strings.Fields(configuredSeed))
	if err != nil {
		return wallet, err
	}
	wallet.seed = seed
	return wallet, nil
}

// Node is the bootstrap node, "" when there is none.
func (w BootstrapWallet) Node() NodeID { return w.node }

// SeedConfigured tells whether a seed was given, usable or not.
func (w BootstrapWallet) SeedConfigured() bool { return w.configured }

// Seed returns the configured seed, when there is a usable one.
func (w BootstrapWallet) Seed() (RecoverySeed, bool) {
	return w.seed, len(w.seed.words) > 0
}

// OnlyRestores tells whether the wallet of the node can only be restored from the configured seed.
func (w BootstrapWallet) OnlyRestores(id NodeID) bool {
	return w.configured && id != "" && id == w.node
}

// MiningRewardsMissing tells whether the bootstrap node should have received mining rewards by now
// and has none: its confirmed balance is empty although the first coinbases are mature.
func MiningRewardsMissing(confirmedSat int64, blockHeight uint32) bool {
	return confirmedSat == 0 && blockHeight > coinbaseMaturity
}
