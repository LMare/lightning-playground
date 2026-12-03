package application

import (
	"context"
	"log"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
)

const (
	// bootstrapRecoveryWindow is how many addresses ahead LND looks for funds when it restores the
	// wallet of the bootstrap node. The mining address is the first one of the seed, and every
	// reward block makes LND go through the whole window again: with 1500 blocks, 100 takes about
	// half a minute where LND's usual 2500 takes about seven minutes.
	bootstrapRecoveryWindow int32 = 100
	// restoreFollowTimeout bounds the follow of a restore: the node is only usable once it has
	// scanned the chain, which grows with its height.
	restoreFollowTimeout = 30 * time.Minute
)

// NodeServiceOption configures optional behaviour of the NodeService.
type NodeServiceOption func(*NodeService)

// WithBootstrapWallet sets the bootstrap node and its configured seed. Without it, every node is
// treated alike.
func WithBootstrapWallet(wallet domain.BootstrapWallet) NodeServiceOption {
	return func(s *NodeService) { s.bootstrap = wallet }
}

// BootstrapStatus is what the page ending the first-run setup shows about the bootstrap node.
type BootstrapStatus struct {
	Node         domain.NodeID
	Availability domain.NodeAvailability
	// SeedConfigured tells that a seed was given; SeedUsable that a wallet can be restored from it.
	SeedConfigured bool
	SeedUsable     bool
	// BalanceKnown tells that ConfirmedSat was read from a usable node.
	BalanceKnown   bool
	ConfirmedSat   int64
	RewardsMissing bool
}

// RestoresOnly returns the node whose wallet can only be restored from the configured seed, ""
// when there is none.
func (s *NodeService) RestoresOnly() domain.NodeID {
	if node := s.bootstrap.Node(); s.bootstrap.OnlyRestores(node) {
		return node
	}
	return ""
}

// BootstrapStatus reports the state of the bootstrap node, with its on-chain balance when it is
// usable. A balance or a height that cannot be read is left unknown, never reported as empty.
func (s *NodeService) BootstrapStatus(ctx context.Context) (BootstrapStatus, error) {
	id := s.bootstrap.Node()
	if id == "" {
		return BootstrapStatus{}, domain.ErrInvalidNodeID
	}
	_, usable := s.bootstrap.Seed()
	status := BootstrapStatus{
		Node:           id,
		Availability:   s.GetAvailability(ctx, id),
		SeedConfigured: s.bootstrap.SeedConfigured(),
		SeedUsable:     usable,
	}
	if status.Availability != domain.NodeUsable {
		return status, nil
	}

	balance, err := s.wallet.GetBalance(ctx, id)
	if err != nil {
		log.Printf("[WARN] no balance for the bootstrap node %q: %v", id, err)
		return status, nil
	}
	status.BalanceKnown = true
	status.ConfirmedSat = balance.OnChain.ConfirmedSat

	info, err := s.inspector.GetInfo(ctx, id)
	if err != nil {
		log.Printf("[WARN] no block height for the bootstrap node %q: %v", id, err)
		return status, nil
	}
	status.RewardsMissing = domain.MiningRewardsMissing(status.ConfirmedSat, info.BlockHeight)
	return status, nil
}

// RestoreBootstrapWallet validates the password, checks that the bootstrap node has no wallet yet
// and restores it from the configured seed, which is never returned. On success it starts the
// follow, like CreateWallet.
func (s *NodeService) RestoreBootstrapWallet(ctx context.Context, recipient domain.Recipient, password, confirmation []byte) error {
	if err := domain.ValidateNewWalletPassword(password, confirmation); err != nil {
		return err
	}
	id := s.bootstrap.Node()
	seed, usable := s.bootstrap.Seed()
	if id == "" || !usable {
		return domain.ErrNoRecoverySeed
	}
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return err
	}
	if state != domain.WalletNonExisting {
		return domain.ErrWalletAlreadyExists
	}

	if err := s.wallet.Restore(ctx, id, password, seed, bootstrapRecoveryWindow); err != nil {
		return err
	}
	s.followWithin(ctx, restoreFollowTimeout, recipient, id)
	return nil
}
