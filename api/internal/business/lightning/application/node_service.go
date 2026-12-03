package application

import (
	"context"
	"log"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// defaultFollowTimeout bounds how long the follow waits for the node to become usable after an
// unlock or a creation; defaultProbeInterval is how often GetInfo is retried once server_active is
// reached. export_test.go lets unit tests override them.
const (
	defaultFollowTimeout = 2 * time.Minute
	defaultProbeInterval = time.Second
)

// NewNodeService builds the node use cases.
func NewNodeService(repo port.NodeRepository, inspector port.NodeInspector, wallet port.WalletGateway, notifier port.NodeNotifier, options ...NodeServiceOption) *NodeService {
	service := &NodeService{
		repo:          repo,
		inspector:     inspector,
		wallet:        wallet,
		notifier:      notifier,
		followTimeout: defaultFollowTimeout,
		probeInterval: defaultProbeInterval,
	}
	for _, option := range options {
		option(service)
	}
	return service
}

// NodeService is the use case set about the nodes themselves.
type NodeService struct {
	repo      port.NodeRepository
	inspector port.NodeInspector
	wallet    port.WalletGateway
	notifier  port.NodeNotifier
	// bootstrap is the node whose wallet is restored from a seed; its zero value restricts none.
	bootstrap domain.BootstrapWallet

	followTimeout time.Duration
	probeInterval time.Duration
}

// ListNodes returns every node the viewer has access to, with its wallet state; the others are
// not even queried. Alias and color are only filled when the node is ready to answer GetInfo;
// unreachable nodes are kept with the state "unreachable".
func (s *NodeService) ListNodes(ctx context.Context, viewer domain.Viewer) ([]domain.NodeSummary, error) {
	ids, err := s.repo.GetNodesIds()
	if err != nil {
		return nil, err
	}

	nodes := make([]domain.NodeSummary, 0, len(ids))
	for _, raw := range ids {
		id, err := domain.ParseNodeID(raw)
		if err != nil {
			log.Printf("[WARN] ignoring node %q: %v", raw, err)
			continue
		}
		if !viewer.CanAccess(id) {
			continue
		}
		state, err := s.inspector.GetWalletState(ctx, id)
		if err != nil {
			log.Printf("[WARN] node %q unreachable: %v", raw, err)
			state = domain.WalletUnreachable
		}
		summary := domain.NodeSummary{ID: id, WalletState: state}
		if state.IsReady() {
			got, err := s.inspector.GetSummary(ctx, id)
			if err != nil {
				log.Printf("[WARN] no summary for node %q: %v", raw, err)
			} else {
				summary = got
				summary.WalletState = state
			}
		}
		nodes = append(nodes, summary)
	}
	return nodes, nil
}

// GetInfo returns the detailed state of a node.
func (s *NodeService) GetInfo(ctx context.Context, id domain.NodeID) (domain.NodeInfo, error) {
	return s.inspector.GetInfo(ctx, id)
}

// GetURI returns the first public URI of a node ("" if none).
func (s *NodeService) GetURI(ctx context.Context, id domain.NodeID) (string, error) {
	info, err := s.inspector.GetInfo(ctx, id)
	if err != nil {
		return "", err
	}
	return info.FirstURI(), nil
}

// UpdateAppearance changes the alias and the color of a node.
func (s *NodeService) UpdateAppearance(ctx context.Context, id domain.NodeID, alias, color string) error {
	return s.inspector.UpdateAppearance(ctx, id, alias, color)
}

// UnlockWallet unlocks the wallet of a locked node. The password is never logged. On success it
// starts the follow, which tells recipient (and every client, for the node state) when the node
// becomes usable or when the follow gives up.
func (s *NodeService) UnlockWallet(ctx context.Context, recipient domain.Recipient, id domain.NodeID, password []byte) error {
	if len(password) == 0 {
		return domain.ErrWalletPasswordRequired
	}
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return err
	}
	switch state {
	case domain.WalletLocked:
		if err := s.wallet.Unlock(ctx, id, password); err != nil {
			return err
		}
		s.follow(ctx, recipient, id)
		return nil
	case domain.WalletNonExisting:
		return domain.ErrWalletNotCreated
	default:
		return domain.ErrWalletNotLocked
	}
}

// CreateWallet validates the password, checks the node has no wallet yet, creates it and returns
// the recovery seed. On success it starts the follow, like UnlockWallet. A bootstrap node with a
// configured seed is refused (domain.ErrWalletMustBeRestored): a random wallet would not own the
// mining address.
func (s *NodeService) CreateWallet(ctx context.Context, recipient domain.Recipient, id domain.NodeID, password, confirmation []byte) (domain.RecoverySeed, error) {
	if s.bootstrap.OnlyRestores(id) {
		return domain.RecoverySeed{}, domain.ErrWalletMustBeRestored
	}
	if err := domain.ValidateNewWalletPassword(password, confirmation); err != nil {
		return domain.RecoverySeed{}, err
	}
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return domain.RecoverySeed{}, err
	}
	if state != domain.WalletNonExisting {
		return domain.RecoverySeed{}, domain.ErrWalletAlreadyExists
	}

	seed, err := s.wallet.Create(ctx, id, password)
	if err != nil {
		return domain.RecoverySeed{}, err
	}
	s.follow(ctx, recipient, id)
	return seed, nil
}

// GetAvailability reports what the UI can offer for a node: the full panel, a call to action, or
// nothing actionable yet. It never returns an error: an unreachable node is just an availability.
func (s *NodeService) GetAvailability(ctx context.Context, id domain.NodeID) domain.NodeAvailability {
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return domain.AvailabilityOf(domain.WalletUnreachable, false)
	}
	rpcAnswers := false
	if state.IsFullyActive() {
		if _, err := s.inspector.GetInfo(ctx, id); err == nil {
			rpcAnswers = true
		}
	}
	return domain.AvailabilityOf(state, rpcAnswers)
}

// GetBalance returns the balances of a node whose wallet is ready.
func (s *NodeService) GetBalance(ctx context.Context, id domain.NodeID) (domain.Balance, error) {
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return domain.Balance{}, err
	}
	if !state.IsReady() {
		return domain.Balance{}, domain.ErrWalletNotReady
	}
	return s.wallet.GetBalance(ctx, id)
}

// follow starts a goroutine watching the wallet state after an unlock or a creation, up to
// followTimeout. It publishes a node-state change on every state update, and tells recipient
// whether the node ended up usable (Ready) or not (NotReady). It never blocks the caller: the
// follow outlives the request that started it (context.WithoutCancel).
func (s *NodeService) follow(ctx context.Context, recipient domain.Recipient, id domain.NodeID) {
	s.followWithin(ctx, s.followTimeout, recipient, id)
}

// followWithin is follow with its own timeout.
func (s *NodeService) followWithin(ctx context.Context, timeout time.Duration, recipient domain.Recipient, id domain.NodeID) {
	followCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	go s.runFollow(followCtx, cancel, recipient, id)
}

func (s *NodeService) runFollow(ctx context.Context, cancel context.CancelFunc, recipient domain.Recipient, id domain.NodeID) {
	defer cancel()

	stream, err := s.wallet.SubscribeState(ctx, id)
	if err != nil {
		log.Printf("[WARN] follow: cannot subscribe to the state of node %q: %v", id, err)
		s.notifier.StateChanged(id)
		s.notifier.NotReady(recipient, id)
		return
	}
	defer stream.Close()

	for {
		state, err := stream.Recv()
		if err != nil {
			log.Printf("[WARN] follow: state stream of node %q ended: %v", id, err)
			s.notifier.StateChanged(id)
			s.notifier.NotReady(recipient, id)
			return
		}

		if !state.IsFullyActive() {
			s.notifier.StateChanged(id)
			continue
		}

		if s.probeUntilReady(ctx, id) {
			s.notifier.StateChanged(id)
			s.notifier.Ready(recipient, id)
		} else {
			s.notifier.StateChanged(id)
			s.notifier.NotReady(recipient, id)
		}
		return
	}
}

// probeUntilReady retries GetInfo every probeInterval until it succeeds or ctx ends.
func (s *NodeService) probeUntilReady(ctx context.Context, id domain.NodeID) bool {
	for {
		if _, err := s.inspector.GetInfo(ctx, id); err == nil {
			return true
		}
		timer := time.NewTimer(s.probeInterval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}
